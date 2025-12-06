package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/google/uuid"
)

// Webhook represents a registered webhook endpoint
type Webhook struct {
	ID          string            `json:"id"`
	URL         string            `json:"url"`
	Secret      string            `json:"secret,omitempty"`
	Description string            `json:"description,omitempty"`
	Events      []string          `json:"events"` // Event types to subscribe to, empty = all
	Headers     map[string]string `json:"headers,omitempty"`
	RetryPolicy RetryPolicy       `json:"retry_policy"`
	Active      bool              `json:"active"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

// RetryPolicy defines how retries are handled
type RetryPolicy struct {
	MaxAttempts     int           `json:"max_attempts"`      // Default: 5
	InitialInterval time.Duration `json:"initial_interval"`  // Default: 10s
	MaxInterval     time.Duration `json:"max_interval"`      // Default: 1h
	Multiplier      float64       `json:"multiplier"`        // Default: 2.0
}

// DefaultRetryPolicy returns sensible defaults
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts:     5,
		InitialInterval: 10 * time.Second,
		MaxInterval:     time.Hour,
		Multiplier:      2.0,
	}
}

// Event represents an incoming event to be delivered
type Event struct {
	ID        string                 `json:"id"`
	Type      string                 `json:"type"`
	Payload   map[string]interface{} `json:"payload"`
	CreatedAt time.Time              `json:"created_at"`
}

// DeliveryStatus represents the current state of a delivery
type DeliveryStatus string

const (
	DeliveryStatusPending    DeliveryStatus = "pending"
	DeliveryStatusProcessing DeliveryStatus = "processing"
	DeliveryStatusDelivered  DeliveryStatus = "delivered"
	DeliveryStatusFailed     DeliveryStatus = "failed"
	DeliveryStatusDead       DeliveryStatus = "dead" // In dead letter queue
)

// Delivery tracks a webhook delivery attempt
type Delivery struct {
	ID              string         `json:"id"`
	WebhookID       string         `json:"webhook_id"`
	EventID         string         `json:"event_id"`
	Status          DeliveryStatus `json:"status"`
	Attempts        int            `json:"attempts"`
	MaxAttempts     int            `json:"max_attempts"`
	LastAttemptAt   *time.Time     `json:"last_attempt_at,omitempty"`
	NextAttemptAt   *time.Time     `json:"next_attempt_at,omitempty"`
	LastStatusCode  int            `json:"last_status_code,omitempty"`
	LastError       string         `json:"last_error,omitempty"`
	LastLatencyMs   int64          `json:"last_latency_ms,omitempty"`
	DeliveredAt     *time.Time     `json:"delivered_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// DeliveryAttempt records a single attempt
type DeliveryAttempt struct {
	ID           string    `json:"id"`
	DeliveryID   string    `json:"delivery_id"`
	AttemptNum   int       `json:"attempt_num"`
	StatusCode   int       `json:"status_code"`
	ResponseBody string    `json:"response_body,omitempty"`
	Error        string    `json:"error,omitempty"`
	LatencyMs    int64     `json:"latency_ms"`
	CreatedAt    time.Time `json:"created_at"`
}

// NewWebhook creates a new webhook with defaults
func NewWebhook(url, description string, events []string) *Webhook {
	now := time.Now().UTC()
	return &Webhook{
		ID:          uuid.New().String(),
		URL:         url,
		Secret:      generateSecret(),
		Description: description,
		Events:      events,
		Headers:     make(map[string]string),
		RetryPolicy: DefaultRetryPolicy(),
		Active:      true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// NewEvent creates a new event
func NewEvent(eventType string, payload map[string]interface{}) *Event {
	return &Event{
		ID:        uuid.New().String(),
		Type:      eventType,
		Payload:   payload,
		CreatedAt: time.Now().UTC(),
	}
}

// NewDelivery creates a delivery for a webhook/event pair
func NewDelivery(webhookID, eventID string, maxAttempts int) *Delivery {
	now := time.Now().UTC()
	return &Delivery{
		ID:          uuid.New().String(),
		WebhookID:   webhookID,
		EventID:     eventID,
		Status:      DeliveryStatusPending,
		Attempts:    0,
		MaxAttempts: maxAttempts,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// generateSecret creates a random secret for signing
func generateSecret() string {
	return uuid.New().String()
}

// SignPayload creates an HMAC-SHA256 signature (Stripe/GitHub style)
func SignPayload(payload []byte, secret string, timestamp int64) string {
	// Format: timestamp.payload
	signedPayload := append([]byte{}, []byte(string(rune(timestamp)))...)
	signedPayload = append(signedPayload, '.')
	signedPayload = append(signedPayload, payload...)

	h := hmac.New(sha256.New, []byte(secret))
	h.Write(signedPayload)
	return hex.EncodeToString(h.Sum(nil))
}

// VerifySignature validates an HMAC signature
func VerifySignature(payload []byte, secret string, timestamp int64, signature string) bool {
	expected := SignPayload(payload, secret, timestamp)
	return hmac.Equal([]byte(expected), []byte(signature))
}

