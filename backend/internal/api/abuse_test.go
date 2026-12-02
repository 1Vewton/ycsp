package api_test

import (
	"net/http"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/1Vewton/ycsp/backend/internal/api"
	"github.com/1Vewton/ycsp/backend/internal/codes"
	"github.com/1Vewton/ycsp/backend/internal/ratelimit"
	"github.com/1Vewton/ycsp/backend/internal/session"
	"github.com/1Vewton/ycsp/backend/internal/tasks"
	"github.com/1Vewton/ycsp/backend/internal/testutil"
	"github.com/1Vewton/ycsp/backend/internal/users"
)

func newAbuseRouter(
	t *testing.T,
	limiters api.AbuseLimiters,
	taskService *tasks.Service,
) (http.Handler, *gorm.DB) {
	t.Helper()

	database := testutil.OpenDatabase(t)
	guard, err := ratelimit.NewGuard(ratelimit.NewMemoryCounter(), ratelimit.Policy{
		MaxAttemptsPerAccount: 5,
		MaxAttemptsPerAddress: 100,
		Window:                time.Minute,
	})
	if err != nil {
		t.Fatalf("NewGuard: %v", err)
	}

	router := api.NewRouter(api.Options{
		ComputeBaseURL: "http://127.0.0.1:1",
		Tasks:          taskService,
		Auth: api.AuthOptions{
			Users:           users.New(database),
			Sessions:        session.NewMemoryStore(),
			SessionLifetime: time.Hour,
			LoginGuard:      guard,
		},
		Abuse: limiters,
	})
	return router, database
}

func TestRegistrationIsRateLimitedPerAddress(t *testing.T) {
	limiter, err := ratelimit.NewLimiter(
		ratelimit.NewMemoryCounter(), "test:register:", 1, time.Minute,
	)
	if err != nil {
		t.Fatalf("NewLimiter: %v", err)
	}
	router, _ := newAbuseRouter(t, api.AbuseLimiters{Registration: limiter}, nil)

	first, firstPayload := performAuthRequest(
		t, router, http.MethodPost, "/api/users",
		`{"display_name":"小明","password":"ycsp2026!"}`, nil,
	)
	if first.Code != http.StatusCreated {
		t.Fatalf("first registration status = %d, want 201", first.Code)
	}
	if firstPayload["code"] != codes.UserRegistered {
		t.Errorf("first registration code = %v", firstPayload["code"])
	}

	second, secondPayload := performAuthRequest(
		t, router, http.MethodPost, "/api/users",
		`{"display_name":"小红","password":"ycsp2026!"}`, nil,
	)
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second registration status = %d, want 429", second.Code)
	}
	if secondPayload["code"] != codes.TooManyAttempts {
		t.Errorf("second registration code = %v, want %q", secondPayload["code"], codes.TooManyAttempts)
	}
}

func TestPasswordResetQuestionIsRateLimitedPerAddress(t *testing.T) {
	limiter, err := ratelimit.NewLimiter(
		ratelimit.NewMemoryCounter(), "test:reset-question:", 1, time.Minute,
	)
	if err != nil {
		t.Fatalf("NewLimiter: %v", err)
	}
	router, database := newAbuseRouter(
		t, api.AbuseLimiters{PasswordResetQuestion: limiter}, nil,
	)
	if _, err := users.New(database).RegisterWithSecurity(
		"小明", "ycsp2026!", "你最喜欢的元素是什么？", "钠元素",
	); err != nil {
		t.Fatalf("RegisterWithSecurity: %v", err)
	}

	first, firstPayload := performAuthRequest(
		t, router, http.MethodPost, "/api/password-resets/question",
		`{"display_name":"小明"}`, nil,
	)
	if first.Code != http.StatusOK {
		t.Fatalf("first question lookup status = %d, want 200", first.Code)
	}
	if firstPayload["code"] != codes.PasswordResetQuestion {
		t.Errorf("first question lookup code = %v", firstPayload["code"])
	}

	second, secondPayload := performAuthRequest(
		t, router, http.MethodPost, "/api/password-resets/question",
		`{"display_name":"小明"}`, nil,
	)
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second question lookup status = %d, want 429", second.Code)
	}
	if secondPayload["code"] != codes.TooManyAttempts {
		t.Errorf(
			"second question lookup code = %v, want %q",
			secondPayload["code"], codes.TooManyAttempts,
		)
	}
}

func TestTaskCreationIsRateLimitedPerAddress(t *testing.T) {
	limiter, err := ratelimit.NewLimiter(
		ratelimit.NewMemoryCounter(), "test:task-create:", 1, time.Minute,
	)
	if err != nil {
		t.Fatalf("NewLimiter: %v", err)
	}
	database := testutil.OpenDatabase(t)
	router, _ := newAbuseRouter(t, api.AbuseLimiters{TaskCreation: limiter}, tasks.New(database, nil))

	first, firstPayload := performAuthRequest(
		t, router, http.MethodPost, "/api/tasks", `{"formula":"NaCl"}`, nil,
	)
	if first.Code != http.StatusCreated {
		t.Fatalf("first task status = %d, want 201", first.Code)
	}
	if firstPayload["code"] != codes.TaskCreated {
		t.Errorf("first task code = %v", firstPayload["code"])
	}

	second, secondPayload := performAuthRequest(
		t, router, http.MethodPost, "/api/tasks", `{"formula":"NaCl"}`, nil,
	)
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second task status = %d, want 429", second.Code)
	}
	if secondPayload["code"] != codes.TooManyAttempts {
		t.Errorf("second task code = %v, want %q", secondPayload["code"], codes.TooManyAttempts)
	}
}
