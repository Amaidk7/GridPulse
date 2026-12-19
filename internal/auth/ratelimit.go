package auth

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	LoginWindow = 15 * time.Minute
	EmailLimit  = 5  // ek email par itne galat attempts
	IPLimit     = 30 // ek IP se itne galat attempts
)

// Limiter sirf GALAT attempts gintta hai. Sahi login counter nahi badhata.
type Limiter interface {
	Blocked(ctx context.Context, key string, limit int) (bool, error)
	RecordFailure(ctx context.Context, key string) error
	Reset(ctx context.Context, key string) error
}

// ---------- Redis ----------

type RedisLimiter struct {
	Client *redis.Client
	Window time.Duration
}

func (l *RedisLimiter) Blocked(ctx context.Context, key string, limit int) (bool, error) {
	n, err := l.Client.Get(ctx, key).Int()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return n >= limit, nil
}

func (l *RedisLimiter) RecordFailure(ctx context.Context, key string) error {
	pipe := l.Client.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, l.Window) // TTL sirf pehli baar lagta hai: fixed window
	_, err := pipe.Exec(ctx)
	return err
}

func (l *RedisLimiter) Reset(ctx context.Context, key string) error {
	return l.Client.Del(ctx, key).Err()
}

// ---------- Memory (fallback aur tests ke liye) ----------

type memEntry struct {
	count   int
	resetAt time.Time
}

type MemoryLimiter struct {
	Window time.Duration
	Now    func() time.Time // tests mein badal sakte hain
	mu     sync.Mutex
	m      map[string]*memEntry
}

func NewMemoryLimiter(window time.Duration) *MemoryLimiter {
	return &MemoryLimiter{Window: window, Now: time.Now, m: make(map[string]*memEntry)}
}

func (l *MemoryLimiter) Blocked(_ context.Context, key string, limit int) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[key]
	if e == nil || !l.Now().Before(e.resetAt) {
		return false, nil
	}
	return e.count >= limit, nil
}

func (l *MemoryLimiter) RecordFailure(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	if len(l.m) > 10_000 { // memory bounded: purane expired entries saaf
		for k, e := range l.m {
			if !now.Before(e.resetAt) {
				delete(l.m, k)
			}
		}
	}
	e := l.m[key]
	if e == nil || !now.Before(e.resetAt) {
		l.m[key] = &memEntry{count: 1, resetAt: now.Add(l.Window)}
		return nil
	}
	e.count++
	return nil
}

func (l *MemoryLimiter) Reset(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
	return nil
}

// ---------- Fallback ----------

// FallbackLimiter: Redis chale to wahi, Redis band ho to in-memory. Login kabhi band nahi hota.
// Hum failures dono mein likhte hain, taaki Redis achanak mare to memory ke paas pehle se ginti ho.
type FallbackLimiter struct {
	Primary   Limiter
	Secondary Limiter
	Log       *slog.Logger
}

func (f *FallbackLimiter) warn(op string, err error) {
	if f.Log != nil {
		f.Log.Warn("rate limiter backend unavailable, using in-memory fallback", "op", op, "err", err)
	}
}

func (f *FallbackLimiter) Blocked(ctx context.Context, key string, limit int) (bool, error) {
	blocked, err := f.Primary.Blocked(ctx, key, limit)
	if err != nil {
		f.warn("blocked", err)
		return f.Secondary.Blocked(ctx, key, limit)
	}
	if blocked {
		return true, nil
	}
	return f.Secondary.Blocked(ctx, key, limit)
}

func (f *FallbackLimiter) RecordFailure(ctx context.Context, key string) error {
	_ = f.Secondary.RecordFailure(ctx, key)
	if err := f.Primary.RecordFailure(ctx, key); err != nil {
		f.warn("record", err)
	}
	return nil
}

func (f *FallbackLimiter) Reset(ctx context.Context, key string) error {
	_ = f.Secondary.Reset(ctx, key)
	if err := f.Primary.Reset(ctx, key); err != nil {
		f.warn("reset", err)
	}
	return nil
}
