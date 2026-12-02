package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// incrementScript 把 INCR 与过期时间放在同一个 Redis 原子操作里。
//
// 原来的 INCR + EXPIRE 分成两步：进程若在两者之间退出，键会失去 TTL，
// 计数可能永久保留；对限流来说这是一个 fail-open 缺口。
var incrementScript = redis.NewScript(`
local count = redis.call("INCR", KEYS[1])
local ttl = redis.call("PTTL", KEYS[1])
if ttl < 0 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
	ttl = tonumber(ARGV[1])
end
return {count, ttl}
`)

// RedisCounter 把计数存在 Redis 里：多实例共享，重启也不清零。
type RedisCounter struct {
	client *redis.Client
}

// NewRedisCounter 用一个已连通的 Redis 客户端创建计数器。
func NewRedisCounter(client *redis.Client) *RedisCounter {
	return &RedisCounter{client: client}
}

func (counter *RedisCounter) Increment(
	ctx context.Context, key string, window time.Duration,
) (int, time.Duration, error) {
	windowMilliseconds := window.Milliseconds()
	if windowMilliseconds <= 0 {
		return 0, 0, fmt.Errorf("ratelimit: window must be positive, got %v", window)
	}

	rawResult, err := incrementScript.Run(
		ctx, counter.client, []string{key}, windowMilliseconds,
	).Result()
	if err != nil {
		return 0, 0, fmt.Errorf("ratelimit: increment %s: %w", key, err)
	}

	values, ok := rawResult.([]any)
	if !ok || len(values) != 2 {
		return 0, 0, fmt.Errorf("ratelimit: unexpected increment result %T", rawResult)
	}
	count, ok := values[0].(int64)
	if !ok {
		return 0, 0, fmt.Errorf("ratelimit: unexpected count %T", values[0])
	}
	remainingMilliseconds, ok := values[1].(int64)
	if !ok {
		return 0, 0, fmt.Errorf("ratelimit: unexpected ttl %T", values[1])
	}

	return int(count), time.Duration(remainingMilliseconds) * time.Millisecond, nil
}

func (counter *RedisCounter) Current(
	ctx context.Context, key string,
) (int, time.Duration, error) {
	rawCount, err := counter.client.Get(ctx, key).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return 0, 0, nil
		}
		return 0, 0, fmt.Errorf("ratelimit: get %s: %w", key, err)
	}

	count, err := strconv.Atoi(rawCount)
	if err != nil {
		return 0, 0, fmt.Errorf("ratelimit: decode count %q: %w", rawCount, err)
	}

	remaining, err := counter.client.TTL(ctx, key).Result()
	if err != nil {
		return count, 0, fmt.Errorf("ratelimit: ttl %s: %w", key, err)
	}
	if remaining < 0 {
		return count, 0, nil
	}
	return count, remaining, nil
}

func (counter *RedisCounter) Reset(ctx context.Context, key string) error {
	if err := counter.client.Del(ctx, key).Err(); err != nil {
		return fmt.Errorf("ratelimit: del %s: %w", key, err)
	}
	return nil
}

var _ Counter = (*RedisCounter)(nil)
