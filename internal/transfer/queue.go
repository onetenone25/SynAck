package transfer

import (
	"context"
	"sync"
)

type chunkTask struct {
	fileIdx  int
	chunkIdx int
	attempts int
}

// workQueue is an unbounded, deadlock-free, context-aware FIFO queue for chunk tasks.
// Idle worker connections pull the next available chunk dynamically (Section 8).
type workQueue struct {
	mu     sync.Mutex
	items  []chunkTask
	closed bool
	notify chan struct{}
}

func newWorkQueue(initialCap int) *workQueue {
	return &workQueue{
		items:  make([]chunkTask, 0, initialCap),
		notify: make(chan struct{}, 1),
	}
}

// Push enqueues a task without ever blocking, waking one waiting worker.
func (q *workQueue) Push(t chunkTask) bool {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return false
	}
	q.items = append(q.items, t)
	q.mu.Unlock()

	select {
	case q.notify <- struct{}{}:
	default:
	}
	return true
}

// Pop removes and returns the next task, or blocks until one arrives, the queue closes,
// or ctx is cancelled.
func (q *workQueue) Pop(ctx context.Context) (chunkTask, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			t := q.items[0]
			q.items = q.items[1:]
			// If more items remain, ensure another worker can also wake up.
			more := len(q.items) > 0
			q.mu.Unlock()
			if more {
				select {
				case q.notify <- struct{}{}:
				default:
				}
			}
			return t, true
		}
		if q.closed {
			q.mu.Unlock()
			return chunkTask{}, false
		}
		q.mu.Unlock()

		select {
		case <-ctx.Done():
			return chunkTask{}, false
		case <-q.notify:
		}
	}
}

// Close marks the queue closed and wakes all blocked workers.
func (q *workQueue) Close() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.notify)
	}
	q.mu.Unlock()
}
