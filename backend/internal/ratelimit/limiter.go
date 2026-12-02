package ratelimit

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Limiter 按一个调用方给定的键统计“尝试次数”，用于注册、找回密码问题查询、
// 匿名任务创建这类不需要区分“账号 / 地址”双维度的接口。
//
// 与 Guard 的区别：
// - Guard 统计“失败次数”，登录成功会清账号计数；
// - Limiter 统计“尝试次数”，成功与失败都计入，达到上限后直接拒绝。
type Limiter struct {
	counter Counter
	prefix  string
	limit   int
	window  time.Duration
}

// NewLimiter 创建限流器；prefix 用于分隔不同业务，key 由调用方传入（IP 或用户编号）。
func NewLimiter(counter Counter, prefix string, limit int, window time.Duration) (*Limiter, error) {
	if counter == nil {
		return nil, fmt.Errorf("ratelimit: limiter counter is nil")
	}
	trimmedPrefix := strings.TrimSpace(prefix)
	if trimmedPrefix == "" {
		return nil, fmt.Errorf("ratelimit: limiter prefix is empty")
	}
	if limit < 1 {
		return nil, fmt.Errorf("ratelimit: limiter limit must be at least 1, got %d", limit)
	}
	if window <= 0 {
		return nil, fmt.Errorf("ratelimit: limiter window must be positive, got %v", window)
	}
	return &Limiter{
		counter: counter,
		prefix:  trimmedPrefix,
		limit:   limit,
		window:  window,
	}, nil
}

// RecordAttempt 记一次尝试并判断是否已超限。
// 返回的等待时间大于 0 表示这次调用应被拒绝；blocked 是同一判断的布尔形式。
func (limiter *Limiter) RecordAttempt(
	ctx context.Context, key string,
) (time.Duration, bool, error) {
	count, remaining, err := limiter.counter.Increment(
		ctx, limiter.counterKey(key), limiter.window,
	)
	if err != nil {
		return 0, false, err
	}
	if count > limiter.limit {
		return positiveWait(remaining, limiter.window), true, nil
	}
	return 0, false, nil
}

// Check 只读取当前计数，不增加计数；返回大于 0 表示该键已用完配额。
func (limiter *Limiter) Check(ctx context.Context, key string) (time.Duration, error) {
	count, remaining, err := limiter.counter.Current(ctx, limiter.counterKey(key))
	if err != nil {
		return 0, err
	}
	if count >= limiter.limit {
		return positiveWait(remaining, limiter.window), nil
	}
	return 0, nil
}

// Reset 清除某个键的计数（测试或管理场景使用）。
func (limiter *Limiter) Reset(ctx context.Context, key string) error {
	return limiter.counter.Reset(ctx, limiter.counterKey(key))
}

func (limiter *Limiter) counterKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		trimmed = "unknown"
	}
	return limiter.prefix + trimmed
}
