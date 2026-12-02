// Package tasks 管理预测任务：创建、排队、执行、取消与查询。
//
// 任务先以 pending 落库再异步计算，接口立刻返回，前端轮询状态（见 backend/README.md）。
package tasks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/1Vewton/ycsp/backend/internal/compute"
	"github.com/1Vewton/ycsp/backend/internal/store"
	"github.com/1Vewton/ycsp/backend/internal/traceid"
)

// Predictor 是“把化学式算成结构”的能力：生产用 compute.Client，测试用假实现。
type Predictor interface {
	Predict(ctx context.Context, formula string) (compute.Prediction, error)
}

// ErrTaskNotFound 表示任务编号不存在。
var ErrTaskNotFound = errors.New("tasks: task not found")

// errTaskNotRunning 表示更新结果时任务已被别的 worker/实例处理，不能覆盖。
var errTaskNotRunning = errors.New("tasks: task is no longer running")

// NotReadyError 表示任务还没有结果：还在排队、计算中，或已取消。
type NotReadyError struct {
	Status string
}

func (err *NotReadyError) Error() string {
	return "tasks: no result while the task is " + err.Status
}

// CancelConflictError 表示当前状态不允许取消：只有排队中的任务能取消。
type CancelConflictError struct {
	Status string
}

func (err *CancelConflictError) Error() string {
	return "tasks: cannot cancel a task that is " + err.Status
}

const (
	// QueueCapacity 是内存队列的缓冲上限；满了任务仍留在 pending，
	// 由 sweepPending 重新入队，所以不需要把内存队列做成无界的。
	QueueCapacity = 64
	// DefaultWorkerCount 是未显式配置时的 worker 数：
	// SQLite 只允许一个写入者，本地开发和测试用一个 worker 最稳。
	DefaultWorkerCount = 1
	// MaxWorkerCount 防止误配出成百上千个 worker 把数据库连接池打满。
	MaxWorkerCount = 16
	// pendingSweepInterval 是补扫 pending 任务的间隔：队列满时被丢掉的任务
	// 最迟在一个间隔后重新入队，与前端 1 秒轮询的节奏一致。
	pendingSweepInterval = time.Second
	// pendingSweepBatchSize 限制一次补扫读取的任务数，积压时也不会每秒拉全表。
	pendingSweepBatchSize = QueueCapacity

	// DefaultHistoryLimit / MaxHistoryLimit 是“我的预测记录”每页条数的默认值与上限。
	DefaultHistoryLimit = 20
	MaxHistoryLimit     = 50

	// DefaultAnonymousTaskRetention 是匿名任务的默认保留期；登录用户的记录不自动删除。
	DefaultAnonymousTaskRetention = 30 * 24 * time.Hour
	// anonymousTaskCleanupInterval 是清理匿名任务的检查间隔；真正删除由保留期决定。
	anonymousTaskCleanupInterval = time.Hour
	// anonymousTaskCleanupBatchSize 限制一次 SQL 删除的编号数量，避免超过
	// SQLite 的参数上限，也避免一个事务锁住太久。
	anonymousTaskCleanupBatchSize = 500
	// anonymousTaskCleanupMaxBatches 限制每小时最多清理多少批，防止清理本身拖住服务。
	anonymousTaskCleanupMaxBatches = 20

	// staleRunningTaskAge 超过这个时间的 running 任务视为进程崩溃残留。
	// 计算客户端超时是 10 秒，2 分钟留给数据库/网络抖动。
	staleRunningTaskAge = 2 * time.Minute
	// staleRunningCheckInterval 是检查崩溃残留 running 任务的间隔。
	staleRunningCheckInterval = 30 * time.Second
)

const (
	// AccessTokenHeader 是匿名任务令牌的请求头名；登录任务不需要它。
	AccessTokenHeader = "X-Task-Token"
	// accessTokenBytes 是匿名任务令牌的随机字节数：32 字节 = 256 位，猜中的概率可以忽略。
	accessTokenBytes = 32
)

// newAccessToken 生成匿名任务令牌，并返回明文与可直接落库的 SHA-256 哈希。
func newAccessToken() (string, string, error) {
	buffer := make([]byte, accessTokenBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", "", fmt.Errorf("tasks: generate access token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(buffer)
	return token, hashAccessToken(token), nil
}

// hashAccessToken 把令牌换成固定长度的十六进制哈希，数据库只存这个值。
func hashAccessToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// AccessTokenMatches 比较请求头里的令牌与数据库中的哈希；
// 先哈希再常量时间比较，避免通过响应时间猜测令牌。
func AccessTokenMatches(token string, storedHash string) bool {
	if token == "" || storedHash == "" {
		return false
	}
	actualHash := hashAccessToken(token)
	return subtle.ConstantTimeCompare([]byte(actualHash), []byte(storedHash)) == 1
}

// HistoryEntry 是一条预测记录：任务本身，以及成功时对应的结构结果。
type HistoryEntry struct {
	Task   store.PredictionTask
	Result *store.StructureResult
}

// HistoryPage 是一页预测记录；Total 是当前账号的全部任务数。
type HistoryPage struct {
	Entries []HistoryEntry
	Total   int64
	Limit   int
	Offset  int
}

// Service 负责任务的落库、排队与执行。
type Service struct {
	database  *gorm.DB
	predictor Predictor
	queue     chan uint
	workers   sync.WaitGroup
	// workerCount 是同时执行任务的 goroutine 数；由 main 按数据库类型配置。
	workerCount int

	// scheduled 记录已经交给队列、还没执行完的任务编号。
	// 补扫会反复读取 pending 任务，靠它避免同一个任务在队列里排队多次。
	scheduled   map[uint]struct{}
	scheduledMu sync.Mutex

	// cleanupMu 保护匿名任务保留期与上次清理时间；补扫 goroutine 与测试可能并发访问。
	cleanupMu      sync.Mutex
	retention      time.Duration
	lastCleanup    time.Time
	lastStaleCheck time.Time
}

// New 创建任务服务，使用默认 worker 数；调用 Start 之前任务只会排队，不会执行。
func New(database *gorm.DB, predictor Predictor) *Service {
	return newService(database, predictor, DefaultWorkerCount)
}

// NewWithWorkers 创建指定 worker 数的任务服务。
// SQLite 建议 1 个；Postgres / MySQL 可以按吞吐需要调大。
func NewWithWorkers(database *gorm.DB, predictor Predictor, workers int) (*Service, error) {
	if workers < 1 || workers > MaxWorkerCount {
		return nil, fmt.Errorf("tasks: worker count must be between 1 and %d", MaxWorkerCount)
	}
	return newService(database, predictor, workers), nil
}

func newService(database *gorm.DB, predictor Predictor, workers int) *Service {
	return &Service{
		database:    database,
		predictor:   predictor,
		queue:       make(chan uint, QueueCapacity),
		workerCount: workers,
		scheduled:   make(map[uint]struct{}, QueueCapacity),
		retention:   DefaultAnonymousTaskRetention,
	}
}

// Start 先把上次没算完的任务重新排队，再启动补扫与后台 worker。
// ctx 取消后它们退出，配合 Stop 等待收尾。
func (service *Service) Start(ctx context.Context) {
	service.requeueUnfinished()

	service.workers.Add(1)
	go service.sweepPending(ctx)

	for workerIndex := 0; workerIndex < service.workerCount; workerIndex++ {
		service.workers.Add(1)
		go service.work(ctx)
	}
}

// Stop 等补扫与 worker 退出（需先取消传给 Start 的 ctx）。
func (service *Service) Stop() {
	service.workers.Wait()
}

// SetAnonymousTaskRetention 设置匿名任务的保留期；0 表示不自动清理。
// 必须在 Start 之前调用（main 在启动 worker 前读取配置）。
func (service *Service) SetAnonymousTaskRetention(retention time.Duration) {
	service.cleanupMu.Lock()
	defer service.cleanupMu.Unlock()

	if retention < 0 {
		// 配置层已经拒绝负数；这里再兜一次，避免误把负值当成“永久保留”。
		service.retention = 0
		return
	}
	service.retention = retention
}

// CleanupAnonymousTasks 删除 created_at 早于 cutoff 的匿名终态任务及其结构结果。
// pending / running 任务不删，避免把还在排队或计算的工作清掉；登录用户的任务不删。
// 返回删除的任务行数，供测试与日志使用。
func (service *Service) CleanupAnonymousTasks(cutoff time.Time) (int64, error) {
	if cutoff.IsZero() {
		return 0, fmt.Errorf("tasks: cleanup cutoff must not be zero")
	}

	terminalStatuses := []string{
		store.TaskStatusSucceeded,
		store.TaskStatusFailed,
		store.TaskStatusCancelled,
	}
	var totalDeleted int64
	for batch := 0; batch < anonymousTaskCleanupMaxBatches; batch++ {
		var taskIDs []uint
		if err := service.database.Model(&store.PredictionTask{}).
			Where("user_id IS NULL AND status IN ? AND created_at < ?", terminalStatuses, cutoff).
			Order("id").
			Limit(anonymousTaskCleanupBatchSize).
			Pluck("id", &taskIDs).Error; err != nil {
			return totalDeleted, err
		}
		if len(taskIDs) == 0 {
			break
		}

		deleted, err := service.deleteAnonymousTasks(taskIDs)
		if err != nil {
			return totalDeleted, err
		}
		totalDeleted += deleted
		if len(taskIDs) < anonymousTaskCleanupBatchSize {
			break
		}
	}
	return totalDeleted, nil
}

// deleteAnonymousTasks 在一个事务里删除一批匿名任务及其结构结果。
func (service *Service) deleteAnonymousTasks(taskIDs []uint) (int64, error) {
	var deleted int64
	err := service.database.Transaction(func(transaction *gorm.DB) error {
		if err := transaction.Where("task_id IN ?", taskIDs).
			Delete(&store.StructureResult{}).Error; err != nil {
			return err
		}
		result := transaction.Where("id IN ?", taskIDs).Delete(&store.PredictionTask{})
		if result.Error != nil {
			return result.Error
		}
		deleted = result.RowsAffected
		return nil
	})
	return deleted, err
}

// cleanupExpiredAnonymousTasks 由补扫循环按固定间隔调用。
// 删除失败只记日志，不能影响 pending 任务的补扫。
func (service *Service) cleanupExpiredAnonymousTasks(now time.Time) {
	service.cleanupMu.Lock()
	retention := service.retention
	lastCleanup := service.lastCleanup
	if retention <= 0 || now.Sub(lastCleanup) < anonymousTaskCleanupInterval {
		service.cleanupMu.Unlock()
		return
	}
	service.lastCleanup = now
	service.cleanupMu.Unlock()

	deleted, err := service.CleanupAnonymousTasks(now.Add(-retention))
	if err != nil {
		log.Printf("tasks: cleanup anonymous tasks: %v", err)
		return
	}
	if deleted > 0 {
		log.Printf("tasks: cleaned up %d anonymous task(s) older than %s", deleted, retention)
	}
}

// Create 建一条 pending 任务并排队，立即返回；userID 为空表示匿名预测。
// ctx 里带着这次请求的 trace_id，worker 调用计算层时继续使用。
func (service *Service) Create(
	ctx context.Context, formula string, userID *uint,
) (*store.PredictionTask, error) {
	task := store.PredictionTask{
		Formula: formula,
		UserID:  userID,
		Status:  store.TaskStatusPending,
		TraceID: traceid.From(ctx),
	}
	// 匿名任务没有账号归属，只能靠一次性令牌证明“这是我创建的任务”；
	// 登录任务按 user_id 校验，不需要令牌。
	if userID == nil {
		token, tokenHash, err := newAccessToken()
		if err != nil {
			return nil, err
		}
		task.AccessToken = token
		task.AccessTokenHash = tokenHash
	}
	if err := service.database.Create(&task).Error; err != nil {
		return nil, err
	}
	if !service.enqueue(task.ID) {
		log.Printf("tasks: queue is full, task %d stays pending for the sweep", task.ID)
	}
	return &task, nil
}

// Get 按编号取任务；不存在时返回 ErrTaskNotFound。
func (service *Service) Get(taskID uint) (*store.PredictionTask, error) {
	var task store.PredictionTask
	if err := service.database.First(&task, taskID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

// Result 取任务的结构结果；还没算完时返回 NotReadyError。
func (service *Service) Result(taskID uint) (*store.StructureResult, error) {
	task, err := service.Get(taskID)
	if err != nil {
		return nil, err
	}
	if task.Status != store.TaskStatusSucceeded {
		return nil, &NotReadyError{Status: task.Status}
	}

	var result store.StructureResult
	if err := service.database.Where("task_id = ?", taskID).First(&result).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 理论上不会发生：结果与 succeeded 在同一事务里写。兜住即可。
			return nil, &NotReadyError{Status: task.Status}
		}
		return nil, err
	}
	return &result, nil
}

// History 按账号分页取预测记录，最新的在前；匿名任务（user_id 为空）不会出现在这里。
func (service *Service) History(userID uint, limit int, offset int) (*HistoryPage, error) {
	if limit <= 0 {
		limit = DefaultHistoryLimit
	}
	if limit > MaxHistoryLimit {
		limit = MaxHistoryLimit
	}
	if offset < 0 {
		offset = 0
	}

	var total int64
	if err := service.database.Model(&store.PredictionTask{}).
		Where("user_id = ?", userID).
		Count(&total).Error; err != nil {
		return nil, err
	}

	var tasks []store.PredictionTask
	if err := service.database.
		Where("user_id = ?", userID).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&tasks).Error; err != nil {
		return nil, err
	}

	resultsByTask := make(map[uint]*store.StructureResult, len(tasks))
	if len(tasks) > 0 {
		taskIDs := make([]uint, 0, len(tasks))
		for _, task := range tasks {
			taskIDs = append(taskIDs, task.ID)
		}

		var results []store.StructureResult
		if err := service.database.
			Where("task_id IN ?", taskIDs).
			Find(&results).Error; err != nil {
			return nil, err
		}
		for index := range results {
			result := results[index]
			resultsByTask[result.TaskID] = &result
		}
	}

	entries := make([]HistoryEntry, 0, len(tasks))
	for _, task := range tasks {
		entries = append(entries, HistoryEntry{
			Task:   task,
			Result: resultsByTask[task.ID],
		})
	}
	return &HistoryPage{
		Entries: entries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
	}, nil
}

// Cancel 只允许取消排队中的任务；已经开始或结束的任务返回 CancelConflictError。
func (service *Service) Cancel(taskID uint) (*store.PredictionTask, error) {
	update := service.database.Model(&store.PredictionTask{}).
		Where("id = ? AND status = ?", taskID, store.TaskStatusPending).
		Updates(map[string]any{
			"status":      store.TaskStatusCancelled,
			"finished_at": time.Now().UTC(),
		})
	if update.Error != nil {
		return nil, update.Error
	}
	if update.RowsAffected == 0 {
		task, err := service.Get(taskID)
		if err != nil {
			return nil, err
		}
		return nil, &CancelConflictError{Status: task.Status}
	}
	return service.Get(taskID)
}

// enqueue 把任务放进队列；同一任务只会放一次。
// 队列满时返回 false，任务仍是 pending，由 sweepPending 稍后重试。
func (service *Service) enqueue(taskID uint) bool {
	if !service.markScheduled(taskID) {
		return true // 已经在队列或执行中
	}
	select {
	case service.queue <- taskID:
		return true
	default:
		service.forgetScheduled(taskID)
		return false
	}
}

// markScheduled 记录任务已经交给队列；重复调用返回 false。
func (service *Service) markScheduled(taskID uint) bool {
	service.scheduledMu.Lock()
	defer service.scheduledMu.Unlock()
	if _, exists := service.scheduled[taskID]; exists {
		return false
	}
	service.scheduled[taskID] = struct{}{}
	return true
}

// forgetScheduled 在任务执行完（或入队失败）后清掉记录。
func (service *Service) forgetScheduled(taskID uint) {
	service.scheduledMu.Lock()
	delete(service.scheduled, taskID)
	service.scheduledMu.Unlock()
}

// sweepPending 周期性补扫 pending 任务：
// 队列满时 enqueue 会放弃，只靠创建时那一次入队会让任务永远停在 pending。
func (service *Service) sweepPending(ctx context.Context) {
	defer service.workers.Done()
	ticker := time.NewTicker(pendingSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().UTC()
			service.requeueStaleRunningTasksIfDue(now)
			service.enqueuePendingTasks()
			service.cleanupExpiredAnonymousTasks(now)
		}
	}
}

// enqueuePendingTasks 读取最早的一批 pending 任务补入队列；
// 队列仍满时剩下的任务留给下一轮，不在这里死等。
func (service *Service) enqueuePendingTasks() {
	// 队列满时补扫也放不进去，等 worker 腾出位置再查数据库。
	if len(service.queue) == cap(service.queue) {
		return
	}

	taskIDs, err := service.pendingTaskIDs()
	if err != nil {
		log.Printf("tasks: load pending tasks for the sweep: %v", err)
		return
	}
	waiting := 0
	for _, taskID := range taskIDs {
		if !service.enqueue(taskID) {
			waiting++
		}
	}
	if waiting > 0 {
		log.Printf("tasks: queue is full, %d pending task(s) wait for the next sweep", waiting)
	}
}

// pendingTaskIDs 按创建顺序取一批 pending 任务编号。
func (service *Service) pendingTaskIDs() ([]uint, error) {
	var taskIDs []uint
	err := service.database.Model(&store.PredictionTask{}).
		Where("status = ?", store.TaskStatusPending).
		Order("created_at, id").
		Limit(pendingSweepBatchSize).
		Pluck("id", &taskIDs).Error
	return taskIDs, err
}

// requeueUnfinished 处理上次进程退出时的残留：
// 只回收超时的 running（崩溃残留），不碰其他实例正在执行的任务；pending 直接重新排队。
func (service *Service) requeueUnfinished() {
	service.requeueStaleRunningTasks(time.Now().UTC())

	taskIDs, err := service.pendingTaskIDs()
	if err != nil {
		log.Printf("tasks: load pending tasks: %v", err)
		return
	}
	waiting := 0
	for _, taskID := range taskIDs {
		if !service.enqueue(taskID) {
			waiting++
		}
	}
	if waiting > 0 {
		log.Printf("tasks: queue is full at startup, %d pending task(s) wait for the sweep", waiting)
	}
}

// requeueStaleRunningTasks 把启动/运行时间早于 staleRunningTaskAge 的 running 任务退回 pending。
// 多实例部署时，别的实例刚开始的任务不会被误回收。
func (service *Service) requeueStaleRunningTasks(now time.Time) {
	cutoff := now.Add(-staleRunningTaskAge)
	update := service.database.Model(&store.PredictionTask{}).
		Where(
			"status = ? AND (started_at IS NULL OR started_at < ?)",
			store.TaskStatusRunning, cutoff,
		).
		Update("status", store.TaskStatusPending)
	if update.Error != nil {
		log.Printf("tasks: reset stale running tasks: %v", update.Error)
		return
	}
	if update.RowsAffected > 0 {
		log.Printf("tasks: reset %d stale running task(s)", update.RowsAffected)
	}
}

// requeueStaleRunningTasksIfDue 由补扫循环限频调用，避免每秒查一次数据库。
func (service *Service) requeueStaleRunningTasksIfDue(now time.Time) {
	service.cleanupMu.Lock()
	lastCheck := service.lastStaleCheck
	if !lastCheck.IsZero() && now.Sub(lastCheck) < staleRunningCheckInterval {
		service.cleanupMu.Unlock()
		return
	}
	service.lastStaleCheck = now
	service.cleanupMu.Unlock()

	service.requeueStaleRunningTasks(now)
}
