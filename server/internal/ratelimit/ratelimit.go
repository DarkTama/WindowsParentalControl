// Package ratelimit is an in-memory token bucket per key.
package ratelimit

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type entry struct {
	lim  *rate.Limiter
	seen time.Time
}

// Limiter keeps one token bucket per key.
type Limiter struct {
	mu    sync.Mutex
	rate  rate.Limit
	burst int
	m     map[string]*entry
	last  time.Time
	now   func() time.Time
}

// New returns a limiter allowing r events per second with the given burst.
func New(r rate.Limit, burst int) *Limiter {
	return &Limiter{rate: r, burst: burst, m: map[string]*entry{}, now: time.Now}
}

// PerMinute converts "n per minute" into a rate.
func PerMinute(n float64) rate.Limit { return rate.Limit(n / 60.0) }

// Allow takes one token for key. When it is refused, retryAfter says how long to wait.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	e := l.m[key]
	if e == nil {
		e = &entry{lim: rate.NewLimiter(l.rate, l.burst)}
		l.m[key] = e
	}
	e.seen = now
	r := e.lim.ReserveN(now, 1)
	if !r.OK() {
		return false, time.Minute
	}
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}

// sweep drops idle keys at most once a minute so the map cannot grow forever.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.last) < time.Minute {
		return
	}
	l.last = now
	for k, e := range l.m {
		if now.Sub(e.seen) > 10*time.Minute {
			delete(l.m, k)
		}
	}
}

// Middleware answers 429 with Retry-After when key(r) is over its limit.
func Middleware(l *Limiter, key func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ok, wait := l.Allow(key(r))
			if !ok {
				secs := int(wait.Seconds()) + 1
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
