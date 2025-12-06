package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gurgel/postbird/internal/queue"
	"github.com/gurgel/postbird/internal/storage"
	"github.com/gurgel/postbird/internal/webhook"
)

// Pool manages a pool of webhook delivery workers
type Pool struct {
	workers    int
	queue      queue.Queue
	storage    storage.Storage
	signer     *webhook.Signer
	httpClient *http.Client
	logger     *slog.Logger

	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	// Metrics
	mu              sync.RWMutex
	deliveredCount  int64
	failedCount     int64
	retriedCount    int64
}

// PoolConfig holds worker pool configuration
type PoolConfig struct {
	Workers        int
	RequestTimeout time.Duration
}

// DefaultPoolConfig returns sensible defaults
func DefaultPoolConfig() PoolConfig {
	return PoolConfig{
		Workers:        10,
		RequestTimeout: 30 * time.Second,
	}
}

// NewPool creates a new worker pool
func NewPool(cfg PoolConfig, q queue.Queue, store storage.Storage, logger *slog.Logger) *Pool {
	ctx, cancel := context.WithCancel(context.Background())

	return &Pool{
		workers: cfg.Workers,
		queue:   q,
		storage: store,
		signer:  webhook.NewSigner(),
		httpClient: &http.Client{
			Timeout: cfg.RequestTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
		logger: logger,
		ctx:    ctx,
		cancel: cancel,
	}
}

// Start launches the worker pool
func (p *Pool) Start() {
	p.logger.Info("starting worker pool", "workers", p.workers)

	for i := 0; i < p.workers; i++ {
		p.wg.Add(1)
		go p.worker(i)
	}

	// Start scheduler for retries
	p.wg.Add(1)
	go p.scheduler()
}

// Stop gracefully shuts down the worker pool
func (p *Pool) Stop() {
	p.logger.Info("stopping worker pool")
	p.cancel()
	p.wg.Wait()
	p.logger.Info("worker pool stopped")
}

// Stats returns current pool statistics
func (p *Pool) Stats() (delivered, failed, retried int64) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.deliveredCount, p.failedCount, p.retriedCount
}

// worker processes jobs from the queue
func (p *Pool) worker(id int) {
	defer p.wg.Done()

	logger := p.logger.With("worker_id", id)
	logger.Debug("worker started")

	for {
		job, err := p.queue.Dequeue(p.ctx)
		if err != nil {
			if p.ctx.Err() != nil {
				logger.Debug("worker shutting down")
				return
			}
			logger.Error("dequeue error", "error", err)
			continue
		}

		p.processJob(logger, job)
	}
}

// processJob handles a single delivery job
func (p *Pool) processJob(logger *slog.Logger, job *queue.Job) {
	ctx := context.Background()

	// Get delivery
	delivery, err := p.storage.GetDelivery(ctx, job.DeliveryID)
	if err != nil || delivery == nil {
		logger.Error("delivery not found", "delivery_id", job.DeliveryID, "error", err)
		return
	}

	// Skip if already delivered or dead
	if delivery.Status == webhook.DeliveryStatusDelivered || delivery.Status == webhook.DeliveryStatusDead {
		logger.Debug("skipping delivery", "delivery_id", job.DeliveryID, "status", delivery.Status)
		return
	}

	// Get webhook
	wh, err := p.storage.GetWebhook(ctx, job.WebhookID)
	if err != nil || wh == nil {
		logger.Error("webhook not found", "webhook_id", job.WebhookID, "error", err)
		p.markDeliveryDead(ctx, delivery, "webhook not found")
		return
	}

	// Skip if webhook is inactive
	if !wh.Active {
		logger.Debug("skipping inactive webhook", "webhook_id", wh.ID)
		p.markDeliveryDead(ctx, delivery, "webhook inactive")
		return
	}

	// Get event
	event, err := p.storage.GetEvent(ctx, job.EventID)
	if err != nil || event == nil {
		logger.Error("event not found", "event_id", job.EventID, "error", err)
		p.markDeliveryDead(ctx, delivery, "event not found")
		return
	}

	logger = logger.With(
		"delivery_id", delivery.ID,
		"webhook_id", wh.ID,
		"event_id", event.ID,
		"attempt", delivery.Attempts+1,
	)

	// Mark as processing
	delivery.Status = webhook.DeliveryStatusProcessing
	p.storage.UpdateDelivery(ctx, delivery)

	// Attempt delivery
	result := p.deliver(logger, wh, event, delivery)

	// Record attempt
	attempt := &webhook.DeliveryAttempt{
		ID:           uuid.New().String(),
		DeliveryID:   delivery.ID,
		AttemptNum:   delivery.Attempts + 1,
		StatusCode:   result.StatusCode,
		ResponseBody: result.ResponseBody,
		Error:        result.Error,
		LatencyMs:    result.LatencyMs,
		CreatedAt:    time.Now().UTC(),
	}
	p.storage.CreateAttempt(ctx, attempt)

	// Update delivery
	now := time.Now().UTC()
	delivery.Attempts++
	delivery.LastAttemptAt = &now
	delivery.LastStatusCode = result.StatusCode
	delivery.LastError = result.Error
	delivery.LastLatencyMs = result.LatencyMs

	if result.Success {
		delivery.Status = webhook.DeliveryStatusDelivered
		delivery.DeliveredAt = &now
		delivery.NextAttemptAt = nil

		p.mu.Lock()
		p.deliveredCount++
		p.mu.Unlock()

		logger.Info("delivery successful", "latency_ms", result.LatencyMs)
	} else if delivery.Attempts >= delivery.MaxAttempts {
		// Move to dead letter queue
		delivery.Status = webhook.DeliveryStatusDead
		delivery.NextAttemptAt = nil

		p.mu.Lock()
		p.failedCount++
		p.mu.Unlock()

		logger.Warn("delivery failed, moved to DLQ", "error", result.Error)
	} else {
		// Schedule retry
		delivery.Status = webhook.DeliveryStatusFailed
		nextRetry := p.calculateNextRetry(delivery.Attempts, wh.RetryPolicy)
		delivery.NextAttemptAt = &nextRetry

		p.mu.Lock()
		p.retriedCount++
		p.mu.Unlock()

		// Enqueue for retry
		retryJob := &queue.Job{
			DeliveryID:  delivery.ID,
			WebhookID:   wh.ID,
			EventID:     event.ID,
			ScheduledAt: nextRetry,
			Attempt:     delivery.Attempts,
		}
		p.queue.EnqueueDelayed(ctx, retryJob, time.Until(nextRetry))

		logger.Warn("delivery failed, scheduling retry",
			"error", result.Error,
			"next_retry", nextRetry,
		)
	}

	p.storage.UpdateDelivery(ctx, delivery)
}

// DeliveryResult holds the outcome of a delivery attempt
type DeliveryResult struct {
	Success      bool
	StatusCode   int
	ResponseBody string
	Error        string
	LatencyMs    int64
}

// deliver performs the actual HTTP request to deliver a webhook
func (p *Pool) deliver(logger *slog.Logger, wh *webhook.Webhook, event *webhook.Event, delivery *webhook.Delivery) DeliveryResult {
	result := DeliveryResult{}

	// Build payload
	payload := map[string]interface{}{
		"id":         event.ID,
		"type":       event.Type,
		"data":       event.Payload,
		"created_at": event.CreatedAt,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		result.Error = fmt.Sprintf("marshal payload: %v", err)
		return result
	}

	// Create request
	req, err := http.NewRequestWithContext(p.ctx, "POST", wh.URL, bytes.NewReader(body))
	if err != nil {
		result.Error = fmt.Sprintf("create request: %v", err)
		return result
	}

	// Add headers
	headers := webhook.GenerateHeaders(p.signer, body, wh, delivery, event)
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// Execute request
	start := time.Now()
	resp, err := p.httpClient.Do(req)
	result.LatencyMs = time.Since(start).Milliseconds()

	if err != nil {
		result.Error = fmt.Sprintf("request failed: %v", err)
		return result
	}
	defer resp.Body.Close()

	result.StatusCode = resp.StatusCode

	// Read response body (limited)
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	result.ResponseBody = string(respBody)

	// Check status code (2xx = success)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		result.Success = true
	} else {
		result.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}

	return result
}

// calculateNextRetry computes the next retry time using exponential backoff with jitter
func (p *Pool) calculateNextRetry(attempt int, policy webhook.RetryPolicy) time.Time {
	// Exponential backoff: base * multiplier^attempt
	delay := float64(policy.InitialInterval)
	for i := 0; i < attempt; i++ {
		delay *= policy.Multiplier
	}

	// Cap at max interval
	if delay > float64(policy.MaxInterval) {
		delay = float64(policy.MaxInterval)
	}

	// Add jitter (±25%)
	jitter := delay * 0.25 * (rand.Float64()*2 - 1)
	delay += jitter

	return time.Now().Add(time.Duration(delay))
}

// markDeliveryDead marks a delivery as dead (DLQ)
func (p *Pool) markDeliveryDead(ctx context.Context, delivery *webhook.Delivery, reason string) {
	delivery.Status = webhook.DeliveryStatusDead
	delivery.LastError = reason
	now := time.Now().UTC()
	delivery.LastAttemptAt = &now
	p.storage.UpdateDelivery(ctx, delivery)

	p.mu.Lock()
	p.failedCount++
	p.mu.Unlock()
}

// scheduler periodically checks for deliveries that need to be retried
func (p *Pool) scheduler() {
	defer p.wg.Done()

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.schedulePendingDeliveries()
		}
	}
}

// schedulePendingDeliveries finds pending deliveries and enqueues them
func (p *Pool) schedulePendingDeliveries() {
	ctx := context.Background()

	deliveries, err := p.storage.GetPendingDeliveries(ctx, time.Now(), 100)
	if err != nil {
		p.logger.Error("failed to get pending deliveries", "error", err)
		return
	}

	for _, d := range deliveries {
		job := &queue.Job{
			DeliveryID:  d.ID,
			WebhookID:   d.WebhookID,
			EventID:     d.EventID,
			ScheduledAt: time.Now(),
			Attempt:     d.Attempts,
		}

		if err := p.queue.Enqueue(ctx, job); err != nil {
			p.logger.Error("failed to enqueue delivery", "delivery_id", d.ID, "error", err)
		}
	}
}

