package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/1Vewton/ycsp/backend/internal/codes"
	"github.com/1Vewton/ycsp/backend/internal/ratelimit"
	"github.com/1Vewton/ycsp/backend/internal/store"
	"github.com/1Vewton/ycsp/backend/internal/tasks"
)

// maxFormulaLength 与数据库列宽一致：化学式最长 64 个字符。
const maxFormulaLength = 64

type createTaskRequest struct {
	Formula string `json:"formula"`
}

// taskPayload 是任务状态的对外形状；错误信息只在失败时出现。
type taskPayload struct {
	ID         uint              `json:"id"`
	Formula    string            `json:"formula"`
	Status     string            `json:"status"`
	CreatedAt  time.Time         `json:"created_at"`
	StartedAt  *time.Time        `json:"started_at"`
	FinishedAt *time.Time        `json:"finished_at"`
	DurationMS *int64            `json:"duration_ms"`
	Error      *taskErrorPayload `json:"error,omitempty"`
	// AccessToken 只在创建匿名任务的成功应答里出现，之后读取任务不会再返回。
	AccessToken string `json:"access_token,omitempty"`
}

type taskErrorPayload struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
}

// taskResultPayload 沿用数据处理层的字段名，前端拿到的结构与 POST /predict 一致。
type taskResultPayload struct {
	Family             string          `json:"family"`
	Prototype          string          `json:"prototype"`
	CoordinationNumber int             `json:"coordination_number"`
	Cell               taskResultCell  `json:"cell"`
	Atoms              json.RawMessage `json:"atoms"`
	Rule               json.RawMessage `json:"rule"`
	Caveats            json.RawMessage `json:"caveats"`
}

type taskResultCell struct {
	EdgeAAngstrom    float64 `json:"edge_a_angstrom"`
	EdgeBAngstrom    float64 `json:"edge_b_angstrom"`
	EdgeCAngstrom    float64 `json:"edge_c_angstrom"`
	AngleAlphaDegree float64 `json:"angle_alpha_degree"`
	AngleBetaDegree  float64 `json:"angle_beta_degree"`
	AngleGammaDegree float64 `json:"angle_gamma_degree"`
}

// taskHistoryResult 是历史列表里展示的结构摘要，不需要整份原子坐标。
type taskHistoryResult struct {
	Family             string `json:"family"`
	Prototype          string `json:"prototype"`
	CoordinationNumber int    `json:"coordination_number"`
}

// taskHistoryItem 是“我的预测记录”里的一条任务；失败时带 error，成功时带 result。
type taskHistoryItem struct {
	ID         uint               `json:"id"`
	Formula    string             `json:"formula"`
	Status     string             `json:"status"`
	CreatedAt  time.Time          `json:"created_at"`
	FinishedAt *time.Time         `json:"finished_at"`
	DurationMS *int64             `json:"duration_ms"`
	Error      *taskErrorPayload  `json:"error,omitempty"`
	Result     *taskHistoryResult `json:"result,omitempty"`
}

func registerTaskRoutes(
	router *gin.Engine,
	service *tasks.Service,
	auth authHandlers,
	creationLimiter *ratelimit.Limiter,
) {
	router.POST("/api/tasks", createTaskHandler(service, auth, creationLimiter))
	router.GET("/api/tasks/:id", getTaskHandler(service, auth))
	router.GET("/api/tasks/:id/result", getTaskResultHandler(service, auth))
	router.POST("/api/tasks/:id/cancel", cancelTaskHandler(service, auth))
	if auth.enabled() {
		router.GET("/api/users/me/tasks", taskHistoryHandler(service, auth))
	}
}

func createTaskHandler(
	service *tasks.Service,
	auth authHandlers,
	creationLimiter *ratelimit.Limiter,
) gin.HandlerFunc {
	return func(context *gin.Context) {
		var request createTaskRequest
		if err := context.ShouldBindJSON(&request); err != nil {
			writeBindError(context, err)
			return
		}

		formula := strings.TrimSpace(request.Formula)
		if formula == "" {
			writeError(context, http.StatusBadRequest, codes.TaskFormulaEmpty, nil)
			return
		}
		if utf8.RuneCountInString(formula) > maxFormulaLength {
			writeError(context, http.StatusBadRequest, codes.TaskFormulaTooLong, gin.H{
				"max_length": maxFormulaLength,
			})
			return
		}

		// 登录了就记下任务归属；没登录也能预测（匿名任务 user_id 为 NULL）。
		ownerID := auth.optionalUserID(context)
		limitKey := addressLimitKey(auth.addresses.Address(context.Request))
		if ownerID != nil {
			limitKey = userLimitKey(*ownerID)
		}
		if retryAfter, blocked := consumeLimit(
			context.Request.Context(), creationLimiter, limitKey,
		); blocked {
			writeTooManyAttempts(context, retryAfter)
			return
		}

		task, err := service.Create(
			context.Request.Context(), formula, ownerID,
		)
		if err != nil {
			writeServerError(context, err)
			return
		}
		writeTask(context, http.StatusCreated, codes.TaskCreated, task)
	}
}

func getTaskHandler(service *tasks.Service, auth authHandlers) gin.HandlerFunc {
	return func(context *gin.Context) {
		task, ok := authorizedTask(context, service, auth)
		if !ok {
			return
		}
		writeTask(context, http.StatusOK, codes.TaskOK, task)
	}
}

func getTaskResultHandler(service *tasks.Service, auth authHandlers) gin.HandlerFunc {
	return func(context *gin.Context) {
		if _, ok := authorizedTask(context, service, auth); !ok {
			return
		}

		taskID, _ := parseTaskID(context)
		result, err := service.Result(taskID)
		if err != nil {
			writeTaskError(context, err, context.Param("id"))
			return
		}
		context.JSON(http.StatusOK, gin.H{
			"service": ServiceName,
			"status":  "ok",
			"code":    codes.TaskResult,
			"result":  resultToPayload(result),
		})
	}
}

func cancelTaskHandler(service *tasks.Service, auth authHandlers) gin.HandlerFunc {
	return func(context *gin.Context) {
		if _, ok := authorizedTask(context, service, auth); !ok {
			return
		}

		taskID, _ := parseTaskID(context)
		task, err := service.Cancel(taskID)
		if err != nil {
			writeTaskError(context, err, context.Param("id"))
			return
		}
		writeTask(context, http.StatusOK, codes.TaskCancelled, task)
	}
}

// authorizedTask 读取任务并检查访问权：
// - 登录任务：当前会话必须属于任务所有者；
// - 匿名任务：必须带创建时返回的 X-Task-Token。
// 未授权统一按“任务不存在”应答，避免用编号探测别人的任务是否存在。
func authorizedTask(
	context *gin.Context, service *tasks.Service, auth authHandlers,
) (*store.PredictionTask, bool) {
	taskID, ok := parseTaskID(context)
	if !ok {
		return nil, false
	}

	task, err := service.Get(taskID)
	if err != nil {
		writeTaskError(context, err, context.Param("id"))
		return nil, false
	}
	if !taskAccessAllowed(context, auth, task) {
		writeError(context, http.StatusNotFound, codes.TaskNotFound, gin.H{
			"task_id": context.Param("id"),
		})
		return nil, false
	}
	return task, true
}

func taskAccessAllowed(
	context *gin.Context, auth authHandlers, task *store.PredictionTask,
) bool {
	if task.UserID != nil {
		userID := auth.optionalUserID(context)
		return userID != nil && *userID == *task.UserID
	}
	return tasks.AccessTokenMatches(
		context.GetHeader(tasks.AccessTokenHeader),
		task.AccessTokenHash,
	)
}

// taskHistoryHandler 返回当前登录账号的预测记录；匿名任务没有归属，不在列表里。
func taskHistoryHandler(service *tasks.Service, auth authHandlers) gin.HandlerFunc {
	return func(context *gin.Context) {
		user, ok := auth.currentUser(context)
		if !ok {
			return
		}

		limit, offset := parseHistoryPaging(context)
		page, err := service.History(user.ID, limit, offset)
		if err != nil {
			writeServerError(context, err)
			return
		}

		items := make([]taskHistoryItem, 0, len(page.Entries))
		for _, entry := range page.Entries {
			task := taskToPayload(&entry.Task)
			item := taskHistoryItem{
				ID:         task.ID,
				Formula:    task.Formula,
				Status:     task.Status,
				CreatedAt:  task.CreatedAt,
				FinishedAt: task.FinishedAt,
				DurationMS: task.DurationMS,
				Error:      task.Error,
			}
			if entry.Result != nil {
				item.Result = &taskHistoryResult{
					Family:             entry.Result.Family,
					Prototype:          entry.Result.Prototype,
					CoordinationNumber: entry.Result.CoordinationNumber,
				}
			}
			items = append(items, item)
		}

		context.JSON(http.StatusOK, gin.H{
			"service": ServiceName,
			"status":  "ok",
			"code":    codes.TaskHistory,
			"tasks":   items,
			"total":   page.Total,
			"limit":   page.Limit,
			"offset":  page.Offset,
		})
	}
}

// parseHistoryPaging 读取 limit / offset；非法值回退默认，不让学生因为地址栏参数看到报错。
func parseHistoryPaging(context *gin.Context) (int, int) {
	limit := tasks.DefaultHistoryLimit
	if rawLimit := context.Query("limit"); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > tasks.MaxHistoryLimit {
		limit = tasks.MaxHistoryLimit
	}

	offset := 0
	if rawOffset := context.Query("offset"); rawOffset != "" {
		if parsed, err := strconv.Atoi(rawOffset); err == nil && parsed > 0 {
			offset = parsed
		}
	}
	return limit, offset
}

func parseTaskID(context *gin.Context) (uint, bool) {
	rawTaskID := context.Param("id")
	taskID, err := strconv.ParseUint(rawTaskID, 10, 64)
	if err != nil || taskID == 0 {
		writeError(context, http.StatusNotFound, codes.TaskNotFound, gin.H{"task_id": rawTaskID})
		return 0, false
	}
	return uint(taskID), true
}

func writeTask(context *gin.Context, statusCode int, code string, task *store.PredictionTask) {
	payload := taskToPayload(task)
	// 明文令牌只在创建匿名任务的应答里出现；读取任务时 task.AccessToken 为空。
	payload.AccessToken = task.AccessToken
	context.JSON(statusCode, gin.H{
		"service": ServiceName,
		"status":  "ok",
		"code":    code,
		"task":    payload,
	})
}

func writeTaskError(context *gin.Context, err error, rawTaskID string) {
	var notReady *tasks.NotReadyError
	var cancelConflict *tasks.CancelConflictError

	switch {
	case errors.Is(err, tasks.ErrTaskNotFound):
		writeError(context, http.StatusNotFound, codes.TaskNotFound, gin.H{"task_id": rawTaskID})
	case errors.As(err, &notReady):
		writeError(context, http.StatusConflict, codes.TaskNotReady, gin.H{"status": notReady.Status})
	case errors.As(err, &cancelConflict):
		writeError(context, http.StatusConflict, codes.TaskCancelConflict, gin.H{
			"status": cancelConflict.Status,
		})
	default:
		writeServerError(context, err)
	}
}

func taskToPayload(task *store.PredictionTask) taskPayload {
	payload := taskPayload{
		ID:         task.ID,
		Formula:    task.Formula,
		Status:     task.Status,
		CreatedAt:  task.CreatedAt.UTC(),
		StartedAt:  utcPointer(task.StartedAt),
		FinishedAt: utcPointer(task.FinishedAt),
		DurationMS: task.DurationMS,
	}
	if task.ErrorCode != "" {
		payload.Error = &taskErrorPayload{
			Code:   task.ErrorCode,
			Params: decodeErrorParams(task.ErrorParams),
		}
	}
	return payload
}

func resultToPayload(result *store.StructureResult) taskResultPayload {
	return taskResultPayload{
		Family:             result.Family,
		Prototype:          result.Prototype,
		CoordinationNumber: result.CoordinationNumber,
		Cell: taskResultCell{
			EdgeAAngstrom:    result.EdgeAAngstrom,
			EdgeBAngstrom:    result.EdgeBAngstrom,
			EdgeCAngstrom:    result.EdgeCAngstrom,
			AngleAlphaDegree: result.AngleAlphaDegree,
			AngleBetaDegree:  result.AngleBetaDegree,
			AngleGammaDegree: result.AngleGammaDegree,
		},
		Atoms:   json.RawMessage(result.Atoms),
		Rule:    json.RawMessage(result.Rule),
		Caveats: json.RawMessage(result.Caveats),
	}
}

func utcPointer(moment *time.Time) *time.Time {
	if moment == nil {
		return nil
	}
	utc := moment.UTC()
	return &utc
}

func decodeErrorParams(rawParams string) map[string]any {
	if rawParams == "" {
		return nil
	}
	params := map[string]any{}
	if err := json.Unmarshal([]byte(rawParams), &params); err != nil {
		return nil
	}
	return params
}
