package api

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// limiter throttles callers with one token bucket per key (an IP or a Lichess
// user id). Buckets refill continuously and are swept once idle. State is
// per-process, matching the single-container deployment.
type limiter struct {
	refill     rate.Limit
	burst      int
	idle       time.Duration
	retryAfter string

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens *rate.Limiter
	seen   time.Time
}

func newLimiter(requests int, window time.Duration) *limiter {
	perToken := window / time.Duration(requests)
	return &limiter{
		refill:     rate.Every(perToken),
		burst:      requests,
		idle:       window,
		retryAfter: strconv.Itoa(max(int(perToken.Round(time.Second)/time.Second), 1)),
		buckets:    make(map[string]*bucket),
		lastSweep:  time.Now(),
	}
}

func (l *limiter) limit(key func(*http.Request) string) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !l.allow(key(r)) {
				w.Header().Set("Retry-After", l.retryAfter)
				writeError(w, http.StatusTooManyRequests, "Rate limit exceeded, please try again later")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (l *limiter) allow(key string) bool {
	now := time.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.sweep(now)

	visitor, ok := l.buckets[key]
	if !ok {
		visitor = &bucket{tokens: rate.NewLimiter(l.refill, l.burst)}
		l.buckets[key] = visitor
	}
	visitor.seen = now

	return visitor.tokens.AllowN(now, 1)
}

func (l *limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.idle {
		return
	}
	for key, visitor := range l.buckets {
		if now.Sub(visitor.seen) >= l.idle {
			delete(l.buckets, key)
		}
	}
	l.lastSweep = now
}
