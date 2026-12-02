package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"github.com/1Vewton/ycsp/backend/internal/ratelimit"
)

func newTestLimiter(t *testing.T) *ratelimit.Limiter {
	t.Helper()

	limiter, err := ratelimit.NewLimiter(
		ratelimit.NewMemoryCounter(), "test:limit:", 2, time.Minute,
	)
	if err != nil {
		t.Fatalf("NewLimiter: %v", err)
	}
	return limiter
}

func TestLimiterRejectsAttemptsAboveTheLimit(t *testing.T) {
	limiter := newTestLimiter(t)
	ctx := context.Background()

	for attempt := 1; attempt <= 2; attempt++ {
		retryAfter, blocked, err := limiter.RecordAttempt(ctx, "10.0.0.1")
		if err != nil {
			t.Fatalf("RecordAttempt %d: %v", attempt, err)
		}
		if blocked || retryAfter != 0 {
			t.Errorf("attempt %d blocked too early (retryAfter=%v)", attempt, retryAfter)
		}
	}

	retryAfter, blocked, err := limiter.RecordAttempt(ctx, "10.0.0.1")
	if err != nil {
		t.Fatalf("RecordAttempt above limit: %v", err)
	}
	if !blocked || retryAfter <= 0 {
		t.Errorf("third attempt = (retryAfter=%v, blocked=%t), want blocked", retryAfter, blocked)
	}

	if wait, err := limiter.Check(ctx, "10.0.0.1"); err != nil || wait <= 0 {
		t.Errorf("Check after limit = (%v, %v), want a positive wait", wait, err)
	}
}

func TestLimiterKeepsKeysIndependent(t *testing.T) {
	limiter := newTestLimiter(t)
	ctx := context.Background()

	for attempt := 0; attempt < 2; attempt++ {
		if _, _, err := limiter.RecordAttempt(ctx, "10.0.0.1"); err != nil {
			t.Fatalf("RecordAttempt: %v", err)
		}
	}
	if _, blocked, err := limiter.RecordAttempt(ctx, "10.0.0.1"); err != nil || !blocked {
		t.Fatalf("first key should be blocked (blocked=%t, err=%v)", blocked, err)
	}

	if _, blocked, err := limiter.RecordAttempt(ctx, "10.0.0.2"); err != nil || blocked {
		t.Errorf("second key should still be allowed (blocked=%t, err=%v)", blocked, err)
	}
}

func TestLimiterResetClearsTheKey(t *testing.T) {
	limiter := newTestLimiter(t)
	ctx := context.Background()

	for attempt := 0; attempt < 2; attempt++ {
		if _, _, err := limiter.RecordAttempt(ctx, "10.0.0.1"); err != nil {
			t.Fatalf("RecordAttempt: %v", err)
		}
	}
	if err := limiter.Reset(ctx, "10.0.0.1"); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if wait, err := limiter.Check(ctx, "10.0.0.1"); err != nil || wait != 0 {
		t.Errorf("Check after Reset = (%v, %v), want zero", wait, err)
	}
}

func TestNewLimiterRejectsInvalidSettings(t *testing.T) {
	counter := ratelimit.NewMemoryCounter()

	if _, err := ratelimit.NewLimiter(nil, "test:", 1, time.Minute); err == nil {
		t.Error("nil counter: expected an error")
	}
	if _, err := ratelimit.NewLimiter(counter, " ", 1, time.Minute); err == nil {
		t.Error("empty prefix: expected an error")
	}
	if _, err := ratelimit.NewLimiter(counter, "test:", 0, time.Minute); err == nil {
		t.Error("zero limit: expected an error")
	}
	if _, err := ratelimit.NewLimiter(counter, "test:", 1, 0); err == nil {
		t.Error("zero window: expected an error")
	}
}
