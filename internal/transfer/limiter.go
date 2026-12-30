package transfer

import (
	"context"
	"sync"
	"time"
)

// Controller allows pausing, resuming, and cancelling an active transfer cleanly (Section 4).
// While paused, workers block without spinning CPU (0% idle CPU rule).
type Controller struct {
	mu        sync.Mutex
	paused    bool
	cancelled bool
	resumeCh  chan struct{}
	cancelCh  chan struct{}
}

// NewController creates a running (unpaused, uncancelled) Controller.
func NewController() *Controller {
	return &Controller{
		cancelCh: make(chan struct{}),
	}
}

// Pause suspends chunk scheduling until Resume or Cancel is called.
func (c *Controller) Pause() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.paused && !c.cancelled {
		c.paused = true
		c.resumeCh = make(chan struct{})
	}
}

// Resume unblocks all paused workers.
func (c *Controller) Resume() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.paused {
		c.paused = false
		if c.resumeCh != nil {
			close(c.resumeCh)
			c.resumeCh = nil
		}
	}
}

// Cancel terminates the transfer and unblocks any paused workers immediately.
func (c *Controller) Cancel() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.cancelled {
		c.cancelled = true
		close(c.cancelCh)
		if c.resumeCh != nil {
			close(c.resumeCh)
			c.resumeCh = nil
		}
	}
}

// IsPaused reports whether the transfer is currently paused.
func (c *Controller) IsPaused() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

// IsCancelled reports whether Cancel has been called.
func (c *Controller) IsCancelled() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancelled
}

// WaitIfPaused blocks while paused, returning ctx.Err() or context.Canceled if cancelled.
func (c *Controller) WaitIfPaused(ctx context.Context) error {
	if c == nil {
		return ctx.Err()
	}
	for {
		c.mu.Lock()
		if c.cancelled {
			c.mu.Unlock()
			return context.Canceled
		}
		if !c.paused {
			c.mu.Unlock()
			return ctx.Err()
		}
		ch := c.resumeCh
		c.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.cancelCh:
			return context.Canceled
		case <-ch:
		}
	}
}

// TokenBucket implements a smooth thread-safe byte-rate limiter (Section 8).
// A rate <= 0 means unlimited.
type TokenBucket struct {
	mu           sync.Mutex
	bytesPerSec  float64
	tokens       float64
	burst        float64
	lastRefill   time.Time
}

// NewTokenBucket creates a rate limiter capped at bytesPerSec (0 = unlimited).
func NewTokenBucket(bytesPerSec int64) *TokenBucket {
	if bytesPerSec <= 0 {
		return nil
	}
	burst := float64(bytesPerSec)
	// Cap initial burst to at most 4MB or 1 second of rate so limiting takes effect quickly.
	if burst > 4*1024*1024 {
		burst = 4 * 1024 * 1024
	}
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	return &TokenBucket{
		bytesPerSec: float64(bytesPerSec),
		tokens:      burst,
		burst:       burst,
		lastRefill:  time.Now(),
	}
}

// Wait consumes n bytes from the bucket, sleeping smoothly if needed until tokens refill.
func (tb *TokenBucket) Wait(ctx context.Context, n int64) error {
	if tb == nil || n <= 0 || tb.bytesPerSec <= 0 {
		return ctx.Err()
	}

	remaining := float64(n)
	for remaining > 0 {
		tb.mu.Lock()
		now := time.Now()
		elapsed := now.Sub(tb.lastRefill).Seconds()
		if elapsed > 0 {
			tb.tokens += elapsed * tb.bytesPerSec
			if tb.tokens > tb.burst {
				tb.tokens = tb.burst
			}
			tb.lastRefill = now
		}

		if tb.tokens >= remaining {
			tb.tokens -= remaining
			tb.mu.Unlock()
			return nil
		}

		if tb.tokens > 0 {
			remaining -= tb.tokens
			tb.tokens = 0
		}
		need := remaining
		if need > tb.burst {
			need = tb.burst
		}
		waitDur := time.Duration((need / tb.bytesPerSec) * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		tb.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
