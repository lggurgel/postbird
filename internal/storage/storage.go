package storage

import (
	"context"
	"time"

	"github.com/gurgel/postbird/internal/webhook"
)

// Storage defines the interface for persistent storage
type Storage interface {
	WebhookStore
	EventStore
	DeliveryStore
	Close() error
}

// WebhookStore handles webhook persistence
type WebhookStore interface {
	CreateWebhook(ctx context.Context, w *webhook.Webhook) error
	GetWebhook(ctx context.Context, id string) (*webhook.Webhook, error)
	ListWebhooks(ctx context.Context, limit, offset int) ([]*webhook.Webhook, error)
	UpdateWebhook(ctx context.Context, w *webhook.Webhook) error
	DeleteWebhook(ctx context.Context, id string) error
	GetWebhooksByEventType(ctx context.Context, eventType string) ([]*webhook.Webhook, error)
}

// EventStore handles event persistence
type EventStore interface {
	CreateEvent(ctx context.Context, e *webhook.Event) error
	GetEvent(ctx context.Context, id string) (*webhook.Event, error)
	ListEvents(ctx context.Context, limit, offset int) ([]*webhook.Event, error)
}

// DeliveryStore handles delivery persistence
type DeliveryStore interface {
	CreateDelivery(ctx context.Context, d *webhook.Delivery) error
	GetDelivery(ctx context.Context, id string) (*webhook.Delivery, error)
	UpdateDelivery(ctx context.Context, d *webhook.Delivery) error
	ListDeliveries(ctx context.Context, limit, offset int) ([]*webhook.Delivery, error)
	ListDeliveriesByWebhook(ctx context.Context, webhookID string, limit, offset int) ([]*webhook.Delivery, error)
	ListDeliveriesByStatus(ctx context.Context, status webhook.DeliveryStatus, limit, offset int) ([]*webhook.Delivery, error)
	GetPendingDeliveries(ctx context.Context, before time.Time, limit int) ([]*webhook.Delivery, error)
	GetDeadLetterDeliveries(ctx context.Context, limit, offset int) ([]*webhook.Delivery, error)

	// Attempts
	CreateAttempt(ctx context.Context, a *webhook.DeliveryAttempt) error
	ListAttempts(ctx context.Context, deliveryID string) ([]*webhook.DeliveryAttempt, error)
}

