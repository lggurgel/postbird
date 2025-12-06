package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gurgel/postbird/internal/queue"
	"github.com/gurgel/postbird/internal/storage"
	"github.com/gurgel/postbird/internal/webhook"
)

// Handler holds API dependencies
type Handler struct {
	storage storage.Storage
	queue   queue.Queue
	logger  *slog.Logger
}

// NewHandler creates a new API handler
func NewHandler(store storage.Storage, q queue.Queue, logger *slog.Logger) *Handler {
	return &Handler{
		storage: store,
		queue:   q,
		logger:  logger,
	}
}

// Response helpers

func respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func respondError(w http.ResponseWriter, status int, message string) {
	respondJSON(w, status, map[string]string{"error": message})
}

// Health check

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "ok",
		"timestamp": time.Now().UTC(),
		"queue_len": h.queue.Len(),
	})
}

// Webhook endpoints

// CreateWebhookRequest is the request body for creating a webhook
type CreateWebhookRequest struct {
	URL         string            `json:"url"`
	Description string            `json:"description,omitempty"`
	Events      []string          `json:"events,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	RetryPolicy *RetryPolicyRequest `json:"retry_policy,omitempty"`
}

// RetryPolicyRequest allows customizing retry policy
type RetryPolicyRequest struct {
	MaxAttempts     int `json:"max_attempts,omitempty"`
	InitialInterval int `json:"initial_interval_seconds,omitempty"`
	MaxInterval     int `json:"max_interval_seconds,omitempty"`
}

// CreateWebhook creates a new webhook endpoint
func (h *Handler) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	var req CreateWebhookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.URL == "" {
		respondError(w, http.StatusBadRequest, "url is required")
		return
	}

	wh := webhook.NewWebhook(req.URL, req.Description, req.Events)

	// Apply custom headers
	if req.Headers != nil {
		wh.Headers = req.Headers
	}

	// Apply custom retry policy
	if req.RetryPolicy != nil {
		if req.RetryPolicy.MaxAttempts > 0 {
			wh.RetryPolicy.MaxAttempts = req.RetryPolicy.MaxAttempts
		}
		if req.RetryPolicy.InitialInterval > 0 {
			wh.RetryPolicy.InitialInterval = time.Duration(req.RetryPolicy.InitialInterval) * time.Second
		}
		if req.RetryPolicy.MaxInterval > 0 {
			wh.RetryPolicy.MaxInterval = time.Duration(req.RetryPolicy.MaxInterval) * time.Second
		}
	}

	if err := h.storage.CreateWebhook(r.Context(), wh); err != nil {
		h.logger.Error("failed to create webhook", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to create webhook")
		return
	}

	h.logger.Info("webhook created", "id", wh.ID, "url", wh.URL)
	respondJSON(w, http.StatusCreated, wh)
}

// ListWebhooks returns all registered webhooks
func (h *Handler) ListWebhooks(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	webhooks, err := h.storage.ListWebhooks(r.Context(), limit, offset)
	if err != nil {
		h.logger.Error("failed to list webhooks", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to list webhooks")
		return
	}

	// Hide secrets in response
	for _, wh := range webhooks {
		wh.Secret = wh.Secret[:8] + "..."
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"webhooks": webhooks,
		"count":    len(webhooks),
	})
}

// GetWebhook returns a single webhook
func (h *Handler) GetWebhook(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	wh, err := h.storage.GetWebhook(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to get webhook", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to get webhook")
		return
	}
	if wh == nil {
		respondError(w, http.StatusNotFound, "webhook not found")
		return
	}

	respondJSON(w, http.StatusOK, wh)
}

// UpdateWebhookRequest is the request body for updating a webhook
type UpdateWebhookRequest struct {
	URL         *string           `json:"url,omitempty"`
	Description *string           `json:"description,omitempty"`
	Events      []string          `json:"events,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Active      *bool             `json:"active,omitempty"`
	RetryPolicy *RetryPolicyRequest `json:"retry_policy,omitempty"`
}

// UpdateWebhook updates a webhook
func (h *Handler) UpdateWebhook(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	wh, err := h.storage.GetWebhook(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to get webhook", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to get webhook")
		return
	}
	if wh == nil {
		respondError(w, http.StatusNotFound, "webhook not found")
		return
	}

	var req UpdateWebhookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.URL != nil {
		wh.URL = *req.URL
	}
	if req.Description != nil {
		wh.Description = *req.Description
	}
	if req.Events != nil {
		wh.Events = req.Events
	}
	if req.Headers != nil {
		wh.Headers = req.Headers
	}
	if req.Active != nil {
		wh.Active = *req.Active
	}
	if req.RetryPolicy != nil {
		if req.RetryPolicy.MaxAttempts > 0 {
			wh.RetryPolicy.MaxAttempts = req.RetryPolicy.MaxAttempts
		}
		if req.RetryPolicy.InitialInterval > 0 {
			wh.RetryPolicy.InitialInterval = time.Duration(req.RetryPolicy.InitialInterval) * time.Second
		}
		if req.RetryPolicy.MaxInterval > 0 {
			wh.RetryPolicy.MaxInterval = time.Duration(req.RetryPolicy.MaxInterval) * time.Second
		}
	}

	if err := h.storage.UpdateWebhook(r.Context(), wh); err != nil {
		h.logger.Error("failed to update webhook", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to update webhook")
		return
	}

	h.logger.Info("webhook updated", "id", wh.ID)
	respondJSON(w, http.StatusOK, wh)
}

// DeleteWebhook removes a webhook
func (h *Handler) DeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if err := h.storage.DeleteWebhook(r.Context(), id); err != nil {
		h.logger.Error("failed to delete webhook", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to delete webhook")
		return
	}

	h.logger.Info("webhook deleted", "id", id)
	w.WriteHeader(http.StatusNoContent)
}

// Event endpoints

// CreateEventRequest is the request body for creating an event
type CreateEventRequest struct {
	Type    string                 `json:"type"`
	Payload map[string]interface{} `json:"payload"`
}

// IngestEvent receives an event and queues it for delivery
func (h *Handler) IngestEvent(w http.ResponseWriter, r *http.Request) {
	var req CreateEventRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.Type == "" {
		respondError(w, http.StatusBadRequest, "type is required")
		return
	}

	event := webhook.NewEvent(req.Type, req.Payload)

	// Save event
	if err := h.storage.CreateEvent(r.Context(), event); err != nil {
		h.logger.Error("failed to create event", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to create event")
		return
	}

	// Get webhooks subscribed to this event type
	webhooks, err := h.storage.GetWebhooksByEventType(r.Context(), event.Type)
	if err != nil {
		h.logger.Error("failed to get webhooks", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to get webhooks")
		return
	}

	// Create deliveries for each webhook
	deliveries := make([]*webhook.Delivery, 0, len(webhooks))
	for _, wh := range webhooks {
		if !storage.WebhookSubscribesToEvent(wh, event.Type) {
			continue
		}

		delivery := webhook.NewDelivery(wh.ID, event.ID, wh.RetryPolicy.MaxAttempts)

		if err := h.storage.CreateDelivery(r.Context(), delivery); err != nil {
			h.logger.Error("failed to create delivery", "webhook_id", wh.ID, "error", err)
			continue
		}

		// Enqueue for delivery
		job := &queue.Job{
			DeliveryID:  delivery.ID,
			WebhookID:   wh.ID,
			EventID:     event.ID,
			ScheduledAt: time.Now(),
			Attempt:     0,
		}
		if err := h.queue.Enqueue(r.Context(), job); err != nil {
			h.logger.Error("failed to enqueue delivery", "delivery_id", delivery.ID, "error", err)
			continue
		}

		deliveries = append(deliveries, delivery)
	}

	h.logger.Info("event ingested",
		"event_id", event.ID,
		"type", event.Type,
		"deliveries", len(deliveries),
	)

	respondJSON(w, http.StatusAccepted, map[string]interface{}{
		"event":      event,
		"deliveries": deliveries,
	})
}

// Delivery endpoints

// GetDelivery returns delivery status
func (h *Handler) GetDelivery(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	delivery, err := h.storage.GetDelivery(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to get delivery", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to get delivery")
		return
	}
	if delivery == nil {
		respondError(w, http.StatusNotFound, "delivery not found")
		return
	}

	// Get attempts
	attempts, _ := h.storage.ListAttempts(r.Context(), id)

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"delivery": delivery,
		"attempts": attempts,
	})
}

// ListDeliveries returns all deliveries
func (h *Handler) ListDeliveries(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	status := r.URL.Query().Get("status")
	webhookID := r.URL.Query().Get("webhook_id")

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	ctx := r.Context()
	var deliveries []*webhook.Delivery
	var err error

	switch {
	case webhookID != "":
		deliveries, err = h.storage.ListDeliveriesByWebhook(ctx, webhookID, limit, offset)
	case status != "":
		deliveries, err = h.storage.ListDeliveriesByStatus(ctx, webhook.DeliveryStatus(status), limit, offset)
	default:
		deliveries, err = h.storage.ListDeliveries(ctx, limit, offset)
	}

	if err != nil {
		h.logger.Error("failed to list deliveries", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to list deliveries")
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"deliveries": deliveries,
		"count":      len(deliveries),
	})
}

// RetryDelivery manually retries a failed delivery
func (h *Handler) RetryDelivery(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	delivery, err := h.storage.GetDelivery(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to get delivery", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to get delivery")
		return
	}
	if delivery == nil {
		respondError(w, http.StatusNotFound, "delivery not found")
		return
	}

	// Allow retry of failed or dead deliveries
	if delivery.Status != webhook.DeliveryStatusFailed && delivery.Status != webhook.DeliveryStatusDead {
		respondError(w, http.StatusBadRequest, "can only retry failed or dead deliveries")
		return
	}

	// Reset delivery for retry
	delivery.Status = webhook.DeliveryStatusPending
	delivery.NextAttemptAt = nil

	if err := h.storage.UpdateDelivery(r.Context(), delivery); err != nil {
		h.logger.Error("failed to update delivery", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to update delivery")
		return
	}

	// Enqueue for immediate delivery
	job := &queue.Job{
		DeliveryID:  delivery.ID,
		WebhookID:   delivery.WebhookID,
		EventID:     delivery.EventID,
		ScheduledAt: time.Now(),
		Attempt:     delivery.Attempts,
	}
	if err := h.queue.Enqueue(r.Context(), job); err != nil {
		h.logger.Error("failed to enqueue delivery", "id", id, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to enqueue delivery")
		return
	}

	h.logger.Info("delivery retry requested", "id", id)
	respondJSON(w, http.StatusOK, map[string]interface{}{
		"message":  "retry scheduled",
		"delivery": delivery,
	})
}

// Dead letter queue

// ListDeadLetterQueue returns deliveries in the DLQ
func (h *Handler) ListDeadLetterQueue(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	deliveries, err := h.storage.GetDeadLetterDeliveries(r.Context(), limit, offset)
	if err != nil {
		h.logger.Error("failed to list DLQ", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to list DLQ")
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"deliveries": deliveries,
		"count":      len(deliveries),
	})
}

// ReplayDeadLetter replays a delivery from the DLQ
func (h *Handler) ReplayDeadLetter(w http.ResponseWriter, r *http.Request) {
	// Same as RetryDelivery but explicitly for DLQ items
	h.RetryDelivery(w, r)
}

// Enqueue directly enqueues a job (internal helper)
func (h *Handler) Enqueue(ctx context.Context, job *queue.Job) error {
	return h.queue.Enqueue(ctx, job)
}

