package queue

import (
	"context"
	"time"
)

// Job represents a delivery job in the queue
type Job struct {
	DeliveryID  string
	WebhookID   string
	EventID     string
	ScheduledAt time.Time
	Attempt     int
}

// Queue defines the interface for job queuing
type Queue interface {
	// Enqueue adds a job to the queue
	Enqueue(ctx context.Context, job *Job) error

	// EnqueueDelayed adds a job to be processed after a delay
	EnqueueDelayed(ctx context.Context, job *Job, delay time.Duration) error

	// Dequeue retrieves a job from the queue (blocking)
	Dequeue(ctx context.Context) (*Job, error)

	// Len returns the current queue length
	Len() int

	// Close shuts down the queue
	Close() error
}

// Priority represents job priority levels
type Priority int

const (
	PriorityLow    Priority = 0
	PriorityNormal Priority = 1
	PriorityHigh   Priority = 2
)

