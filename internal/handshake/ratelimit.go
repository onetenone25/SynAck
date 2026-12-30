package handshake

import (
	"net"
	"sync"
	"time"
)

// RateLimiter implements exponential backoff cooldown for repeated failed or
// rejected handshake attempts from unfamiliar peers (Section 6).
type RateLimiter struct {
	mu          sync.Mutex
	entries     map[string]*rateEntry
	maxFailures int
	baseBackoff time.Duration
	maxBackoff  time.Duration
	nowFn       func() time.Time
}

type rateEntry struct {
	failures  int
	blockedTo time.Time
}

// NewRateLimiter creates a conservative stranger rate limiter:
// after 3 failed/rejected attempts, blocks for 1m, 2m, 4m... up to 15m.
func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		entries:     make(map[string]*rateEntry),
		maxFailures: 3,
		baseBackoff: 1 * time.Minute,
		maxBackoff:  15 * time.Minute,
		nowFn:       time.Now,
	}
}

// Allow checks whether remoteAddr is currently allowed to initiate a handshake.
// If blocked, returns false and the remaining cooldown duration.
func (r *RateLimiter) Allow(remoteAddr string) (bool, time.Duration) {
	if r == nil {
		return true, 0
	}
	host := extractHost(remoteAddr)
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.entries[host]
	if !ok {
		return true, 0
	}
	now := r.nowFn()
	if now.Before(e.blockedTo) {
		return false, e.blockedTo.Sub(now)
	}
	return true, 0
}

// RecordFailure increments failure count and applies exponential backoff once threshold is hit.
func (r *RateLimiter) RecordFailure(remoteAddr string) time.Duration {
	if r == nil {
		return 0
	}
	host := extractHost(remoteAddr)
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.entries[host]
	if !ok {
		e = &rateEntry{}
		r.entries[host] = e
	}
	e.failures++
	if e.failures >= r.maxFailures {
		shift := e.failures - r.maxFailures
		if shift > 6 {
			shift = 6
		}
		backoff := r.baseBackoff << shift
		if backoff > r.maxBackoff {
			backoff = r.maxBackoff
		}
		e.blockedTo = r.nowFn().Add(backoff)
		return backoff
	}
	return 0
}

// RecordSuccess clears any accumulated failure history for remoteAddr.
func (r *RateLimiter) RecordSuccess(remoteAddr string) {
	if r == nil {
		return
	}
	host := extractHost(remoteAddr)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.entries, host)
}

func extractHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}
