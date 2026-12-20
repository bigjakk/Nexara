package api

import (
	"context"
	"log/slog"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/pkg/redisutil"
)

// sharedLimitScript counts one hit in a fixed window: INCR, an expiry when the key has
// none yet (its first hit), and the count and the window's milliseconds left back.
var sharedLimitScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
local ttl = redis.call('PTTL', KEYS[1])
if ttl < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
  ttl = tonumber(ARGV[1])
end
return {n, ttl}
`)

const (
	sharedLimitKeyPrefix = "rl:"
	// sharedLimitTimeout bounds the Redis round trip; past it the hit is counted locally.
	sharedLimitTimeout = 500 * time.Millisecond
	// sharedLimitRetryAfter is how long a server counts locally once Redis failed it, so an
	// outage costs one timeout every few seconds rather than one per request.
	sharedLimitRetryAfter = 5 * time.Second
	sharedLimitWarnEvery  = time.Minute
)

// sharedLimitState is the Server's memory of Redis failing its limiters: when to ask again
// and when it last said so in the log (both Unix nanoseconds).
type sharedLimitState struct {
	retryAt atomic.Int64
	warned  atomic.Int64
}

// sharedLimiter is limiter.New(cfg) with the counts kept in Redis, so every replica spends one
// budget and a restart keeps it. Fiber's own Storage option cannot do that: it reads, then
// writes under a lock held in one process only, so replicas lose each other's hits, and it
// fails the request when the store does. This counts a fixed window with one script and
// answers as Fiber's limiter does: X-RateLimit-* on a request it lets through, Retry-After and
// the plain-text 429 on one it refuses. A Redis error, or no answer within sharedLimitTimeout,
// counts the hit in a per-process limiter instead, which is never less than the per-process
// limit, and logs at most once a minute. Without Redis it is limiter.New(cfg).
//
// The Redis key is the KeyGenerator's, so two limiters must not share one key unless they
// mean to share the budget (fingerprintFetchLimiter takes a bucket name for that reason).
// It counts Max, Expiration, KeyGenerator, Next and LimitReached; any other option panics.
func (s *Server) sharedLimiter(cfg limiter.Config) fiber.Handler {
	if cfg.Storage != nil || cfg.MaxFunc != nil || cfg.ExpirationFunc != nil || cfg.LimiterMiddleware != nil ||
		cfg.SkipFailedRequests || cfg.SkipSuccessfulRequests || cfg.DisableHeaders ||
		cfg.KeyGenerator == nil || cfg.Max <= 0 || cfg.Expiration <= 0 {
		panic("sharedLimiter: give Max, Expiration and KeyGenerator; it supports no other counting option")
	}
	local := limiter.New(cfg)
	if s.redis == nil {
		return local
	}
	rdb, state := s.redis, &s.sharedLimits
	windowMs := cfg.Expiration.Milliseconds()
	limitReached := cfg.LimitReached
	if limitReached == nil {
		limitReached = func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusTooManyRequests) }
	}
	return func(c fiber.Ctx) error {
		if cfg.Next != nil && cfg.Next(c) {
			return c.Next()
		}
		if time.Now().UnixNano() < state.retryAt.Load() {
			return local(c)
		}
		key := sharedLimitKeyPrefix + cfg.KeyGenerator(c) // a copy: the call may outlive the request
		ctx, cancel := context.WithTimeout(c.Context(), sharedLimitTimeout)
		// Bounded here: the production client's reads wait out its ReadTimeout whatever the context says.
		res, err := redisutil.BoundedByContext(ctx, func(ctx context.Context) ([]int64, error) {
			return sharedLimitScript.Run(ctx, rdb, []string{key}, windowMs).Int64Slice()
		})
		cancel()
		if err == nil && len(res) != 2 {
			err = redis.Nil
		}
		if err != nil {
			now := time.Now()
			state.retryAt.Store(now.Add(sharedLimitRetryAfter).UnixNano())
			if last := state.warned.Load(); now.UnixNano()-last >= int64(sharedLimitWarnEvery) &&
				state.warned.CompareAndSwap(last, now.UnixNano()) {
				slog.Warn("rate limits: Redis did not answer, counting in this instance until it does", "error", err)
			}
			return local(c)
		}
		resetIn := strconv.FormatInt((res[1]+999)/1000, 10)
		remaining := cfg.Max - int(res[0])
		if remaining < 0 {
			c.Set(fiber.HeaderRetryAfter, resetIn)
			return limitReached(c)
		}
		err = c.Next()
		if !c.IsAbandoned() {
			c.Set("X-RateLimit-Limit", strconv.Itoa(cfg.Max))
			c.Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
			c.Set("X-RateLimit-Reset", resetIn)
		}
		return err
	}
}
