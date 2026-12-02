// 数据管理层（Go + Gin）入口：读取配置并启动服务。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/1Vewton/ycsp/backend/internal/api"
	"github.com/1Vewton/ycsp/backend/internal/compute"
	"github.com/1Vewton/ycsp/backend/internal/env"
	"github.com/1Vewton/ycsp/backend/internal/ratelimit"
	"github.com/1Vewton/ycsp/backend/internal/session"
	"github.com/1Vewton/ycsp/backend/internal/store"
	"github.com/1Vewton/ycsp/backend/internal/tasks"
	"github.com/1Vewton/ycsp/backend/internal/users"
)

// .env 未提供对应项时使用的默认值。
const (
	defaultListenHost     = "127.0.0.1"
	defaultListenPort     = 8000
	defaultComputeBaseURL = "http://127.0.0.1:8001"
	// 默认用 SQLite 文件：零安装就能跑；它只用于本地开发和测试。
	// 生产必须设置 YCSP_ENV=production + YCSP_DB_DRIVER=postgres。
	defaultDatabaseDriver = store.DriverSQLite
	defaultDatabaseDSN    = "ycsp.db"
	// 会话默认存 Redis；本地没有 Redis 时可设 YCSP_SESSION_DRIVER=memory（仅单机开发）。
	defaultSessionDriver          = session.DriverRedis
	defaultRedisURL               = "redis://127.0.0.1:6379/0"
	defaultSessionLifetimeSeconds = 7 * 24 * 60 * 60 // 7 天
	defaultCookieSecure           = false
	// 登录失败限流：同一昵称 15 分钟内失败 5 次、同一地址失败 20 次即锁定 15 分钟。
	defaultLoginMaxAttemptsPerAccount = 5
	defaultLoginMaxAttemptsPerAddress = 20
	defaultLoginBlockSeconds          = 15 * 60
	// 默认不信任任何反向代理：只有显式配置后才会读 X-Forwarded-For。
	defaultTrustedProxies = ""

	// 非登录接口的刷接口限制：注册、找回密码问题查询、任务创建。
	// 任务创建按登录用户或匿名地址计数，其余按地址计数。
	defaultAbuseWindowSeconds = 15 * 60
	// 默认值按“一个班共用一个出口 IP”估：注册/找回密码留出 50 次，
	// 预测留出 200 次；仍能挡住批量刷接口，又不会误伤正常课堂。
	defaultRegistrationMaxAttempts    = 50
	defaultResetQuestionMaxAttempts   = 50
	defaultTaskCreateMaxAttempts      = 200
	defaultAnonymousTaskRetentionDays = 30

	// HTTP 服务器超时：防止慢连接长期占住连接。
	serverReadHeaderTimeout = 5 * time.Second
	serverReadTimeout       = 15 * time.Second
	serverWriteTimeout      = 30 * time.Second
	serverIdleTimeout       = 60 * time.Second

	// 运行环境：development / test 允许 SQLite；production 要求服务端数据库。
	environmentDevelopment = "development"
	environmentTest        = "test"
	environmentProduction  = "production"

	// worker 默认值：SQLite 单写者，1 个 worker；服务端数据库可以并发算。
	sqliteDefaultTaskWorkers = 1
	serverDefaultTaskWorkers = 4

	redisPingTimeout = 3 * time.Second

	envFilePath = ".env"
)

// appSettings 是数据管理层的运行配置。
type appSettings struct {
	environment    string
	listenHost     string
	listenPort     int
	computeBaseURL string
	database       store.Settings
	autoMigrate    bool
	taskWorkers    int
	sessions       sessionSettings
	loginLimit     loginLimitSettings
	abuseLimits    abuseLimitSettings
	taskRetention  int // 天；0 表示不自动清理匿名任务
	trustedProxies []netip.Prefix
}

// sessionSettings 是登录会话的配置。
type sessionSettings struct {
	driver       string
	redisURL     string
	lifetime     time.Duration
	secureCookie bool
}

// loginLimitSettings 是登录失败限流的阈值。
type loginLimitSettings struct {
	maxAttemptsPerAccount int
	maxAttemptsPerAddress int
	window                time.Duration
}

// abuseLimitSettings 是注册、找回密码问题查询与任务创建的尝试限流。
type abuseLimitSettings struct {
	registrationMaxAttempts  int
	resetQuestionMaxAttempts int
	taskCreateMaxAttempts    int
	window                   time.Duration
}

func main() {
	migrateOnly := flag.Bool(
		"migrate-only",
		false,
		"create or update the database schema, then exit",
	)
	flag.Parse()

	env.Load(envFilePath)

	settings, err := readSettings()
	if err != nil {
		log.Fatal(err)
	}

	database, err := store.Open(settings.database)
	if err != nil {
		log.Fatal(err)
	}
	sqlDatabase, err := database.DB()
	if err != nil {
		log.Fatalf("db: read connection pool: %v", err)
	}
	defer sqlDatabase.Close()

	// 生产默认关闭启动时自动迁移；部署流程用 -migrate-only 单独跑一次。
	if *migrateOnly {
		if err := store.Migrate(database); err != nil {
			log.Fatal(err)
		}
		log.Printf("%s database schema is up to date; exiting", api.ServiceName)
		return
	}
	if settings.autoMigrate {
		if err := store.Migrate(database); err != nil {
			log.Fatal(err)
		}
	} else if err := store.EnsureSchema(database); err != nil {
		log.Fatal(err)
	} else {
		log.Printf(
			"%s auto-migrate is disabled; database schema verified",
			api.ServiceName,
		)
	}

	sessionStore, loginCounter, closeSessionBackend, err := newSessionBackend(settings.sessions)
	if err != nil {
		log.Fatal(err)
	}
	defer closeSessionBackend()

	loginGuard, err := ratelimit.NewGuard(loginCounter, ratelimit.Policy{
		MaxAttemptsPerAccount: settings.loginLimit.maxAttemptsPerAccount,
		MaxAttemptsPerAddress: settings.loginLimit.maxAttemptsPerAddress,
		Window:                settings.loginLimit.window,
	})
	if err != nil {
		log.Fatal(err)
	}

	registrationLimiter, err := ratelimit.NewLimiter(
		loginCounter,
		"ycsp:register:",
		settings.abuseLimits.registrationMaxAttempts,
		settings.abuseLimits.window,
	)
	if err != nil {
		log.Fatal(err)
	}
	resetQuestionLimiter, err := ratelimit.NewLimiter(
		loginCounter,
		"ycsp:reset-question:",
		settings.abuseLimits.resetQuestionMaxAttempts,
		settings.abuseLimits.window,
	)
	if err != nil {
		log.Fatal(err)
	}
	taskCreateLimiter, err := ratelimit.NewLimiter(
		loginCounter,
		"ycsp:task-create:",
		settings.abuseLimits.taskCreateMaxAttempts,
		settings.abuseLimits.window,
	)
	if err != nil {
		log.Fatal(err)
	}

	taskService, err := tasks.NewWithWorkers(
		database,
		compute.NewClient(settings.computeBaseURL),
		settings.taskWorkers,
	)
	if err != nil {
		log.Fatal(err)
	}
	taskService.SetAnonymousTaskRetention(
		time.Duration(settings.taskRetention) * 24 * time.Hour,
	)
	workerContext, stopWorkers := context.WithCancel(context.Background())
	taskService.Start(workerContext)
	// defer 后进先出：先停 worker，再由更早注册的 defer 关闭数据库连接。
	defer func() {
		stopWorkers()
		taskService.Stop()
	}()

	router := api.NewRouter(api.Options{
		ComputeBaseURL: settings.computeBaseURL,
		Tasks:          taskService,
		Auth: api.AuthOptions{
			Users:           users.New(database),
			Sessions:        sessionStore,
			SessionLifetime: settings.sessions.lifetime,
			SecureCookies:   settings.sessions.secureCookie,
			LoginGuard:      loginGuard,
			TrustedProxies:  settings.trustedProxies,
		},
		Abuse: api.AbuseLimiters{
			Registration:          registrationLimiter,
			PasswordResetQuestion: resetQuestionLimiter,
			TaskCreation:          taskCreateLimiter,
		},
	})

	address := fmt.Sprintf("%s:%d", settings.listenHost, settings.listenPort)
	// 只打印驱动名，不打印 DSN：连接串里可能有密码。
	log.Printf("%s environment: %s", api.ServiceName, settings.environment)
	log.Printf(
		"%s database driver: %s (auto_migrate=%t, task_workers=%d)",
		api.ServiceName,
		settings.database.Driver,
		settings.autoMigrate,
		settings.taskWorkers,
	)
	log.Printf("%s session store: %s", api.ServiceName, settings.sessions.driver)
	if len(settings.trustedProxies) == 0 {
		log.Printf(
			"%s trusted proxies: none (login rate limit uses the direct peer address)",
			api.ServiceName,
		)
	} else {
		log.Printf("%s trusted proxies: %d", api.ServiceName, len(settings.trustedProxies))
	}
	log.Printf("%s listening on http://%s", api.ServiceName, address)
	server := newHTTPServer(address, router)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("%s failed to start: %v", api.ServiceName, err)
	}
}

// newHTTPServer 给 Gin 套上显式的读写超时，避免慢连接长期占用连接。
func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
}

// newSessionBackend 按配置创建会话存储与登录失败计数器（两者共用同一个后端）。
// 返回的 close 在进程退出时释放连接。Redis 连不上时直接失败：
// 登录功能半死不活比启动失败更难排查。
func newSessionBackend(
	settings sessionSettings,
) (session.Store, ratelimit.Counter, func(), error) {
	switch settings.driver {
	case session.DriverRedis:
		options, err := redis.ParseURL(settings.redisURL)
		if err != nil {
			return nil, nil, nil, fmt.Errorf(
				"session: invalid YCSP_REDIS_URL %q: %w", settings.redisURL, err,
			)
		}
		client := redis.NewClient(options)

		pingContext, cancel := context.WithTimeout(context.Background(), redisPingTimeout)
		defer cancel()
		if err := client.Ping(pingContext).Err(); err != nil {
			_ = client.Close()
			return nil, nil, nil, fmt.Errorf(
				"session: redis unreachable at %s: %w (本地没有 Redis 时可设 YCSP_SESSION_DRIVER=memory)",
				settings.redisURL, err,
			)
		}
		return session.NewRedisStore(client),
			ratelimit.NewRedisCounter(client),
			func() { _ = client.Close() },
			nil

	case session.DriverMemory:
		log.Printf("warning: sessions and login counters live in process memory; restarting signs everyone out")
		return session.NewMemoryStore(), ratelimit.NewMemoryCounter(), func() {}, nil

	default:
		return nil, nil, nil, fmt.Errorf(
			"session: unsupported YCSP_SESSION_DRIVER %q, choose %s or %s",
			settings.driver, session.DriverRedis, session.DriverMemory,
		)
	}
}

// readSettings 读取运行配置，缺项时用默认值。
func readSettings() (appSettings, error) {
	environment, err := readEnvironment()
	if err != nil {
		return appSettings{}, err
	}

	listenPort, err := env.GetInt("YCSP_BACKEND_PORT", defaultListenPort)
	if err != nil {
		return appSettings{}, err
	}
	if listenPort < 1 || listenPort > 65535 {
		return appSettings{}, fmt.Errorf(
			"env: YCSP_BACKEND_PORT must be between 1 and 65535, got %d",
			listenPort,
		)
	}

	// SQLite 有默认文件名；其他引擎的 DSN 含地址与账号，不能瞎猜，必须显式给出。
	databaseDriver := strings.ToLower(strings.TrimSpace(env.Get("YCSP_DB_DRIVER", defaultDatabaseDriver)))
	databaseDSN := env.Get("YCSP_DB_DSN", "")
	if databaseDSN == "" && databaseDriver == store.DriverSQLite {
		databaseDSN = defaultDatabaseDSN
	}
	if environment == environmentProduction && databaseDriver == store.DriverSQLite {
		return appSettings{}, fmt.Errorf(
			"env: sqlite is only for development and tests; set YCSP_DB_DRIVER=postgres in production",
		)
	}

	databaseMaxOpenConns, err := readNonNegativeInt("YCSP_DB_MAX_OPEN_CONNS")
	if err != nil {
		return appSettings{}, err
	}
	databaseMaxIdleConns, err := readNonNegativeInt("YCSP_DB_MAX_IDLE_CONNS")
	if err != nil {
		return appSettings{}, err
	}
	databaseLifetimeSeconds, err := readNonNegativeInt("YCSP_DB_CONN_MAX_LIFETIME_SECONDS")
	if err != nil {
		return appSettings{}, err
	}

	// 生产默认不自动建表/改表；部署时用 `go run . -migrate-only` 单独迁移。
	autoMigrateDefault := environment != environmentProduction
	autoMigrate, err := env.GetBool("YCSP_DB_AUTO_MIGRATE", autoMigrateDefault)
	if err != nil {
		return appSettings{}, err
	}

	taskWorkers, err := readTaskWorkers(databaseDriver)
	if err != nil {
		return appSettings{}, err
	}

	sessionLifetimeSeconds, err := env.GetInt(
		"YCSP_SESSION_LIFETIME_SECONDS", defaultSessionLifetimeSeconds,
	)
	if err != nil {
		return appSettings{}, err
	}
	if sessionLifetimeSeconds <= 0 {
		return appSettings{}, fmt.Errorf(
			"env: YCSP_SESSION_LIFETIME_SECONDS must be positive, got %d",
			sessionLifetimeSeconds,
		)
	}
	cookieSecure, err := env.GetBool("YCSP_COOKIE_SECURE", defaultCookieSecure)
	if err != nil {
		return appSettings{}, err
	}

	loginMaxAttempts, err := env.GetInt(
		"YCSP_LOGIN_MAX_ATTEMPTS", defaultLoginMaxAttemptsPerAccount,
	)
	if err != nil {
		return appSettings{}, err
	}
	loginAddressAttempts, err := env.GetInt(
		"YCSP_LOGIN_IP_MAX_ATTEMPTS", defaultLoginMaxAttemptsPerAddress,
	)
	if err != nil {
		return appSettings{}, err
	}
	loginBlockSeconds, err := env.GetInt("YCSP_LOGIN_BLOCK_SECONDS", defaultLoginBlockSeconds)
	if err != nil {
		return appSettings{}, err
	}

	abuseWindowSeconds, err := env.GetInt(
		"YCSP_ABUSE_WINDOW_SECONDS", defaultAbuseWindowSeconds,
	)
	if err != nil {
		return appSettings{}, err
	}
	if abuseWindowSeconds <= 0 {
		return appSettings{}, fmt.Errorf(
			"env: YCSP_ABUSE_WINDOW_SECONDS must be positive, got %d",
			abuseWindowSeconds,
		)
	}
	registrationMaxAttempts, err := env.GetInt(
		"YCSP_REGISTRATION_MAX_ATTEMPTS", defaultRegistrationMaxAttempts,
	)
	if err != nil {
		return appSettings{}, err
	}
	resetQuestionMaxAttempts, err := env.GetInt(
		"YCSP_RESET_QUESTION_MAX_ATTEMPTS", defaultResetQuestionMaxAttempts,
	)
	if err != nil {
		return appSettings{}, err
	}
	taskCreateMaxAttempts, err := env.GetInt(
		"YCSP_TASK_CREATE_MAX_ATTEMPTS", defaultTaskCreateMaxAttempts,
	)
	if err != nil {
		return appSettings{}, err
	}
	for name, attempts := range map[string]int{
		"YCSP_REGISTRATION_MAX_ATTEMPTS":   registrationMaxAttempts,
		"YCSP_RESET_QUESTION_MAX_ATTEMPTS": resetQuestionMaxAttempts,
		"YCSP_TASK_CREATE_MAX_ATTEMPTS":    taskCreateMaxAttempts,
	} {
		if attempts < 1 {
			return appSettings{}, fmt.Errorf(
				"env: %s must be at least 1, got %d", name, attempts,
			)
		}
	}
	taskRetentionDays, err := env.GetInt(
		"YCSP_TASK_RETENTION_DAYS", defaultAnonymousTaskRetentionDays,
	)
	if err != nil {
		return appSettings{}, err
	}
	if taskRetentionDays < 0 {
		return appSettings{}, fmt.Errorf(
			"env: YCSP_TASK_RETENTION_DAYS must be zero or positive, got %d",
			taskRetentionDays,
		)
	}

	trustedProxies, err := api.ParseTrustedProxies(
		env.Get("YCSP_TRUSTED_PROXIES", defaultTrustedProxies),
	)
	if err != nil {
		return appSettings{}, err
	}

	return appSettings{
		environment:    environment,
		listenHost:     env.Get("YCSP_BACKEND_HOST", defaultListenHost),
		listenPort:     listenPort,
		computeBaseURL: env.Get("YCSP_COMPUTE_BASE_URL", defaultComputeBaseURL),
		database: store.Settings{
			Driver:          databaseDriver,
			DSN:             databaseDSN,
			MaxOpenConns:    databaseMaxOpenConns,
			MaxIdleConns:    databaseMaxIdleConns,
			ConnMaxLifetime: time.Duration(databaseLifetimeSeconds) * time.Second,
		},
		autoMigrate: autoMigrate,
		taskWorkers: taskWorkers,
		sessions: sessionSettings{
			driver:       env.Get("YCSP_SESSION_DRIVER", defaultSessionDriver),
			redisURL:     env.Get("YCSP_REDIS_URL", defaultRedisURL),
			lifetime:     time.Duration(sessionLifetimeSeconds) * time.Second,
			secureCookie: cookieSecure,
		},
		loginLimit: loginLimitSettings{
			maxAttemptsPerAccount: loginMaxAttempts,
			maxAttemptsPerAddress: loginAddressAttempts,
			window:                time.Duration(loginBlockSeconds) * time.Second,
		},
		abuseLimits: abuseLimitSettings{
			registrationMaxAttempts:  registrationMaxAttempts,
			resetQuestionMaxAttempts: resetQuestionMaxAttempts,
			taskCreateMaxAttempts:    taskCreateMaxAttempts,
			window:                   time.Duration(abuseWindowSeconds) * time.Second,
		},
		taskRetention:  taskRetentionDays,
		trustedProxies: trustedProxies,
	}, nil
}

// readEnvironment 读取运行环境；默认 development，生产必须显式设置。
func readEnvironment() (string, error) {
	value := strings.ToLower(strings.TrimSpace(env.Get("YCSP_ENV", environmentDevelopment)))
	switch value {
	case environmentDevelopment, environmentTest, environmentProduction:
		return value, nil
	default:
		return "", fmt.Errorf(
			"env: YCSP_ENV must be %s, %s, or %s, got %q",
			environmentDevelopment, environmentTest, environmentProduction, value,
		)
	}
}

// readNonNegativeInt 读取“0 表示按驱动默认”的整数配置，负数直接报错。
func readNonNegativeInt(key string) (int, error) {
	value, err := env.GetInt(key, 0)
	if err != nil {
		return 0, err
	}
	if value < 0 {
		return 0, fmt.Errorf("env: %s must be zero or positive, got %d", key, value)
	}
	return value, nil
}

// readTaskWorkers 读取 worker 数；0 表示按数据库类型自动选择。
func readTaskWorkers(databaseDriver string) (int, error) {
	workers, err := env.GetInt("YCSP_TASK_WORKERS", 0)
	if err != nil {
		return 0, err
	}
	if workers == 0 {
		if databaseDriver == store.DriverSQLite {
			return sqliteDefaultTaskWorkers, nil
		}
		return serverDefaultTaskWorkers, nil
	}
	if workers < 1 || workers > tasks.MaxWorkerCount {
		return 0, fmt.Errorf(
			"env: YCSP_TASK_WORKERS must be between 1 and %d (0 = automatic), got %d",
			tasks.MaxWorkerCount, workers,
		)
	}
	return workers, nil
}
