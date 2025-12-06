package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// SignatureHeader is the header name for the signature
	SignatureHeader = "X-Postbird-Signature"
	// TimestampHeader is the header name for the timestamp
	TimestampHeader = "X-Postbird-Timestamp"
	// WebhookIDHeader is the header name for the webhook ID
	WebhookIDHeader = "X-Postbird-Webhook-ID"
	// DeliveryIDHeader is the header name for the delivery ID
	DeliveryIDHeader = "X-Postbird-Delivery-ID"
	// EventTypeHeader is the header name for the event type
	EventTypeHeader = "X-Postbird-Event-Type"
)

// Signer handles webhook signature creation and verification
type Signer struct {
	// SignatureScheme is the scheme version (v1)
	SignatureScheme string
	// Tolerance is how old a timestamp can be before rejection
	Tolerance time.Duration
}

// NewSigner creates a new signer with defaults
func NewSigner() *Signer {
	return &Signer{
		SignatureScheme: "v1",
		Tolerance:       5 * time.Minute,
	}
}

// Sign creates a signature for the given payload
// Returns signature in format: t=timestamp,v1=signature
func (s *Signer) Sign(payload []byte, secret string) (signature string, timestamp int64) {
	timestamp = time.Now().Unix()
	sig := s.computeSignature(payload, secret, timestamp)
	signature = fmt.Sprintf("t=%d,%s=%s", timestamp, s.SignatureScheme, sig)
	return signature, timestamp
}

// Verify validates a signature
func (s *Signer) Verify(payload []byte, secret, signature string) error {
	parts := parseSignature(signature)

	// Extract timestamp
	tsStr, ok := parts["t"]
	if !ok {
		return fmt.Errorf("missing timestamp in signature")
	}

	timestamp, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid timestamp: %w", err)
	}

	// Check timestamp tolerance
	signedAt := time.Unix(timestamp, 0)
	if time.Since(signedAt) > s.Tolerance {
		return fmt.Errorf("signature timestamp too old")
	}

	// Extract signature
	expectedSig, ok := parts[s.SignatureScheme]
	if !ok {
		return fmt.Errorf("missing %s signature", s.SignatureScheme)
	}

	// Compute and compare
	actualSig := s.computeSignature(payload, secret, timestamp)
	if !hmac.Equal([]byte(expectedSig), []byte(actualSig)) {
		return fmt.Errorf("signature mismatch")
	}

	return nil
}

// computeSignature creates the HMAC-SHA256 signature
func (s *Signer) computeSignature(payload []byte, secret string, timestamp int64) string {
	// Signed payload format: timestamp.payload (like Stripe)
	signedPayload := fmt.Sprintf("%d.%s", timestamp, string(payload))

	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(signedPayload))
	return hex.EncodeToString(h.Sum(nil))
}

// parseSignature parses a signature string into key-value pairs
func parseSignature(signature string) map[string]string {
	result := make(map[string]string)
	pairs := strings.Split(signature, ",")
	for _, pair := range pairs {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) == 2 {
			result[kv[0]] = kv[1]
		}
	}
	return result
}

// GenerateHeaders creates all the headers for a webhook delivery
func GenerateHeaders(signer *Signer, payload []byte, webhook *Webhook, delivery *Delivery, event *Event) map[string]string {
	headers := make(map[string]string)

	// Copy custom headers from webhook
	for k, v := range webhook.Headers {
		headers[k] = v
	}

	// Add signature
	signature, timestamp := signer.Sign(payload, webhook.Secret)
	headers[SignatureHeader] = signature
	headers[TimestampHeader] = strconv.FormatInt(timestamp, 10)

	// Add metadata headers
	headers[WebhookIDHeader] = webhook.ID
	headers[DeliveryIDHeader] = delivery.ID
	headers[EventTypeHeader] = event.Type
	headers["Content-Type"] = "application/json"
	headers["User-Agent"] = "Postbird/1.0"

	return headers
}

