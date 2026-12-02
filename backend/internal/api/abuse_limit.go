package api

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/1Vewton/ycsp/backend/internal/ratelimit"
	"github.com/1Vewton/ycsp/backend/internal/traceid"
)

// consumeLimit 记一次尝试并判断是否超过配额。
// 计数后端出错时放行并记日志：限流坏了不应把学生整体挡在门外；
// 真正需要强一致性的登录限流仍由 loginGuard 单独负责。
func consumeLimit(
	ctx context.Context, limiter *ratelimit.Limiter, key string,
) (time.Duration, bool) {
	if limiter == nil {
		return 0, false
	}
	retryAfter, blocked, err := limiter.RecordAttempt(ctx, key)
	if err != nil {
		log.Printf(
			"%s abuse limit: request_id=%s error=%v",
			ServiceName, traceid.From(ctx), err,
		)
		return 0, false
	}
	return retryAfter, blocked
}

// addressLimitKey 把地址包装成可读的键，避免和用户编号撞上。
func addressLimitKey(address string) string {
	return "ip:" + address
}

// userLimitKey 给登录用户用的键；匿名任务仍按地址统计。
func userLimitKey(userID uint) string {
	return "user:" + strconv.FormatUint(uint64(userID), 10)
}
