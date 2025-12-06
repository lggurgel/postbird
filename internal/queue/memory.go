package queue

import (
	"container/heap"
	"context"
	"sync"
	"time"
)

// MemoryQueue implements Queue using in-memory channels and a priority heap
type MemoryQueue struct {
	jobs     chan *Job
	delayed  *delayedHeap
	mu       sync.Mutex
	closed   bool
	closeCh  chan struct{}
	wg       sync.WaitGroup
}

// NewMemoryQueue creates a new in-memory queue
func NewMemoryQueue(bufferSize int) *MemoryQueue {
	q := &MemoryQueue{
		jobs:    make(chan *Job, bufferSize),
		delayed: &delayedHeap{},
		closeCh: make(chan struct{}),
	}
	heap.Init(q.delayed)

	// Start delayed job processor
	q.wg.Add(1)
	go q.processDelayed()

	return q
}

// Enqueue adds a job to the queue immediately
func (q *MemoryQueue) Enqueue(ctx context.Context, job *Job) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return ErrQueueClosed
	}
	q.mu.Unlock()

	job.ScheduledAt = time.Now()

	select {
	case q.jobs <- job:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-q.closeCh:
		return ErrQueueClosed
	}
}

// EnqueueDelayed adds a job to be processed after a delay
func (q *MemoryQueue) EnqueueDelayed(ctx context.Context, job *Job, delay time.Duration) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return ErrQueueClosed
	}

	job.ScheduledAt = time.Now().Add(delay)
	heap.Push(q.delayed, &delayedJob{
		job:      job,
		runAfter: job.ScheduledAt,
	})

	return nil
}

// Dequeue retrieves a job from the queue (blocking)
func (q *MemoryQueue) Dequeue(ctx context.Context) (*Job, error) {
	select {
	case job := <-q.jobs:
		return job, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-q.closeCh:
		return nil, ErrQueueClosed
	}
}

// Len returns the current queue length
func (q *MemoryQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs) + q.delayed.Len()
}

// Close shuts down the queue
func (q *MemoryQueue) Close() error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	q.closed = true
	close(q.closeCh)
	q.mu.Unlock()

	q.wg.Wait()
	close(q.jobs)
	return nil
}

// processDelayed moves delayed jobs to the main queue when ready
func (q *MemoryQueue) processDelayed() {
	defer q.wg.Done()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-q.closeCh:
			return
		case <-ticker.C:
			q.moveReadyJobs()
		}
	}
}

// moveReadyJobs moves jobs that are ready to run to the main queue
func (q *MemoryQueue) moveReadyJobs() {
	q.mu.Lock()
	defer q.mu.Unlock()

	now := time.Now()
	for q.delayed.Len() > 0 {
		next := (*q.delayed)[0]
		if next.runAfter.After(now) {
			break
		}

		job := heap.Pop(q.delayed).(*delayedJob).job
		select {
		case q.jobs <- job:
		default:
			// Queue full, put back
			heap.Push(q.delayed, &delayedJob{job: job, runAfter: now})
			return
		}
	}
}

// delayedJob wraps a job with its scheduled run time
type delayedJob struct {
	job      *Job
	runAfter time.Time
}

// delayedHeap implements heap.Interface for delayed jobs
type delayedHeap []*delayedJob

func (h delayedHeap) Len() int           { return len(h) }
func (h delayedHeap) Less(i, j int) bool { return h[i].runAfter.Before(h[j].runAfter) }
func (h delayedHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

func (h *delayedHeap) Push(x interface{}) {
	*h = append(*h, x.(*delayedJob))
}

func (h *delayedHeap) Pop() interface{} {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[0 : n-1]
	return x
}

// ErrQueueClosed is returned when operations are attempted on a closed queue
var ErrQueueClosed = &queueError{msg: "queue is closed"}

type queueError struct {
	msg string
}

func (e *queueError) Error() string {
	return e.msg
}

