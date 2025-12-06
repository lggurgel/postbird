package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/gurgel/postbird/internal/webhook"
)

// SQLiteStore implements Storage using SQLite
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore creates a new SQLite store
func NewSQLiteStore(dsn string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// Enable WAL mode for better concurrency
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, fmt.Errorf("enable WAL: %w", err)
	}

	// Enable foreign keys
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}

	store := &SQLiteStore{db: db}
	if err := store.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}

	return store, nil
}

// Close closes the database connection
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// migrate creates the database schema
func (s *SQLiteStore) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS webhooks (
		id TEXT PRIMARY KEY,
		url TEXT NOT NULL,
		secret TEXT NOT NULL,
		description TEXT,
		events TEXT,
		headers TEXT,
		retry_max_attempts INTEGER DEFAULT 5,
		retry_initial_interval INTEGER DEFAULT 10000000000,
		retry_max_interval INTEGER DEFAULT 3600000000000,
		retry_multiplier REAL DEFAULT 2.0,
		active INTEGER DEFAULT 1,
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS events (
		id TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		payload TEXT NOT NULL,
		created_at DATETIME NOT NULL
	);

	CREATE INDEX IF NOT EXISTS idx_events_type ON events(type);

	CREATE TABLE IF NOT EXISTS deliveries (
		id TEXT PRIMARY KEY,
		webhook_id TEXT NOT NULL,
		event_id TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending',
		attempts INTEGER DEFAULT 0,
		max_attempts INTEGER DEFAULT 5,
		last_attempt_at DATETIME,
		next_attempt_at DATETIME,
		last_status_code INTEGER,
		last_error TEXT,
		last_latency_ms INTEGER,
		delivered_at DATETIME,
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (webhook_id) REFERENCES webhooks(id),
		FOREIGN KEY (event_id) REFERENCES events(id)
	);

	CREATE INDEX IF NOT EXISTS idx_deliveries_status ON deliveries(status);
	CREATE INDEX IF NOT EXISTS idx_deliveries_webhook ON deliveries(webhook_id);
	CREATE INDEX IF NOT EXISTS idx_deliveries_next_attempt ON deliveries(next_attempt_at);

	CREATE TABLE IF NOT EXISTS delivery_attempts (
		id TEXT PRIMARY KEY,
		delivery_id TEXT NOT NULL,
		attempt_num INTEGER NOT NULL,
		status_code INTEGER,
		response_body TEXT,
		error TEXT,
		latency_ms INTEGER,
		created_at DATETIME NOT NULL,
		FOREIGN KEY (delivery_id) REFERENCES deliveries(id)
	);

	CREATE INDEX IF NOT EXISTS idx_attempts_delivery ON delivery_attempts(delivery_id);
	`

	_, err := s.db.Exec(schema)
	return err
}

// Webhook operations

func (s *SQLiteStore) CreateWebhook(ctx context.Context, w *webhook.Webhook) error {
	events, _ := json.Marshal(w.Events)
	headers, _ := json.Marshal(w.Headers)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO webhooks (id, url, secret, description, events, headers,
			retry_max_attempts, retry_initial_interval, retry_max_interval, retry_multiplier,
			active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.URL, w.Secret, w.Description, string(events), string(headers),
		w.RetryPolicy.MaxAttempts, int64(w.RetryPolicy.InitialInterval),
		int64(w.RetryPolicy.MaxInterval), w.RetryPolicy.Multiplier,
		w.Active, w.CreatedAt, w.UpdatedAt,
	)
	return err
}

func (s *SQLiteStore) GetWebhook(ctx context.Context, id string) (*webhook.Webhook, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, url, secret, description, events, headers,
			retry_max_attempts, retry_initial_interval, retry_max_interval, retry_multiplier,
			active, created_at, updated_at
		FROM webhooks WHERE id = ?`, id)

	return s.scanWebhook(row)
}

func (s *SQLiteStore) ListWebhooks(ctx context.Context, limit, offset int) ([]*webhook.Webhook, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, url, secret, description, events, headers,
			retry_max_attempts, retry_initial_interval, retry_max_interval, retry_multiplier,
			active, created_at, updated_at
		FROM webhooks ORDER BY created_at DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanWebhooks(rows)
}

func (s *SQLiteStore) UpdateWebhook(ctx context.Context, w *webhook.Webhook) error {
	events, _ := json.Marshal(w.Events)
	headers, _ := json.Marshal(w.Headers)
	w.UpdatedAt = time.Now().UTC()

	_, err := s.db.ExecContext(ctx, `
		UPDATE webhooks SET url = ?, description = ?, events = ?, headers = ?,
			retry_max_attempts = ?, retry_initial_interval = ?, retry_max_interval = ?, retry_multiplier = ?,
			active = ?, updated_at = ?
		WHERE id = ?`,
		w.URL, w.Description, string(events), string(headers),
		w.RetryPolicy.MaxAttempts, int64(w.RetryPolicy.InitialInterval),
		int64(w.RetryPolicy.MaxInterval), w.RetryPolicy.Multiplier,
		w.Active, w.UpdatedAt, w.ID,
	)
	return err
}

func (s *SQLiteStore) DeleteWebhook(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM webhooks WHERE id = ?", id)
	return err
}

func (s *SQLiteStore) GetWebhooksByEventType(ctx context.Context, eventType string) ([]*webhook.Webhook, error) {
	// Get webhooks that subscribe to this event type or all events (empty array)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, url, secret, description, events, headers,
			retry_max_attempts, retry_initial_interval, retry_max_interval, retry_multiplier,
			active, created_at, updated_at
		FROM webhooks
		WHERE active = 1 AND (events = '[]' OR events = 'null' OR events LIKE ?)`,
		"%"+eventType+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanWebhooks(rows)
}

func (s *SQLiteStore) scanWebhook(row *sql.Row) (*webhook.Webhook, error) {
	var w webhook.Webhook
	var events, headers string
	var initialInterval, maxInterval int64

	err := row.Scan(
		&w.ID, &w.URL, &w.Secret, &w.Description, &events, &headers,
		&w.RetryPolicy.MaxAttempts, &initialInterval, &maxInterval, &w.RetryPolicy.Multiplier,
		&w.Active, &w.CreatedAt, &w.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	w.RetryPolicy.InitialInterval = time.Duration(initialInterval)
	w.RetryPolicy.MaxInterval = time.Duration(maxInterval)
	json.Unmarshal([]byte(events), &w.Events)
	json.Unmarshal([]byte(headers), &w.Headers)

	return &w, nil
}

func (s *SQLiteStore) scanWebhooks(rows *sql.Rows) ([]*webhook.Webhook, error) {
	var webhooks []*webhook.Webhook
	for rows.Next() {
		var w webhook.Webhook
		var events, headers string
		var initialInterval, maxInterval int64

		err := rows.Scan(
			&w.ID, &w.URL, &w.Secret, &w.Description, &events, &headers,
			&w.RetryPolicy.MaxAttempts, &initialInterval, &maxInterval, &w.RetryPolicy.Multiplier,
			&w.Active, &w.CreatedAt, &w.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}

		w.RetryPolicy.InitialInterval = time.Duration(initialInterval)
		w.RetryPolicy.MaxInterval = time.Duration(maxInterval)
		json.Unmarshal([]byte(events), &w.Events)
		json.Unmarshal([]byte(headers), &w.Headers)

		webhooks = append(webhooks, &w)
	}
	return webhooks, rows.Err()
}

// Event operations

func (s *SQLiteStore) CreateEvent(ctx context.Context, e *webhook.Event) error {
	payload, _ := json.Marshal(e.Payload)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO events (id, type, payload, created_at)
		VALUES (?, ?, ?, ?)`,
		e.ID, e.Type, string(payload), e.CreatedAt,
	)
	return err
}

func (s *SQLiteStore) GetEvent(ctx context.Context, id string) (*webhook.Event, error) {
	var e webhook.Event
	var payload string

	err := s.db.QueryRowContext(ctx, `
		SELECT id, type, payload, created_at FROM events WHERE id = ?`, id).
		Scan(&e.ID, &e.Type, &payload, &e.CreatedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	json.Unmarshal([]byte(payload), &e.Payload)
	return &e, nil
}

func (s *SQLiteStore) ListEvents(ctx context.Context, limit, offset int) ([]*webhook.Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, type, payload, created_at FROM events
		ORDER BY created_at DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []*webhook.Event
	for rows.Next() {
		var e webhook.Event
		var payload string

		if err := rows.Scan(&e.ID, &e.Type, &payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(payload), &e.Payload)
		events = append(events, &e)
	}
	return events, rows.Err()
}

// Delivery operations

func (s *SQLiteStore) CreateDelivery(ctx context.Context, d *webhook.Delivery) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO deliveries (id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.WebhookID, d.EventID, string(d.Status), d.Attempts, d.MaxAttempts,
		d.LastAttemptAt, d.NextAttemptAt, d.LastStatusCode, d.LastError, d.LastLatencyMs,
		d.DeliveredAt, d.CreatedAt, d.UpdatedAt,
	)
	return err
}

func (s *SQLiteStore) GetDelivery(ctx context.Context, id string) (*webhook.Delivery, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at
		FROM deliveries WHERE id = ?`, id)

	return s.scanDelivery(row)
}

func (s *SQLiteStore) UpdateDelivery(ctx context.Context, d *webhook.Delivery) error {
	d.UpdatedAt = time.Now().UTC()

	_, err := s.db.ExecContext(ctx, `
		UPDATE deliveries SET status = ?, attempts = ?, last_attempt_at = ?,
			next_attempt_at = ?, last_status_code = ?, last_error = ?, last_latency_ms = ?,
			delivered_at = ?, updated_at = ?
		WHERE id = ?`,
		string(d.Status), d.Attempts, d.LastAttemptAt, d.NextAttemptAt,
		d.LastStatusCode, d.LastError, d.LastLatencyMs, d.DeliveredAt, d.UpdatedAt, d.ID,
	)
	return err
}

func (s *SQLiteStore) ListDeliveries(ctx context.Context, limit, offset int) ([]*webhook.Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at
		FROM deliveries ORDER BY created_at DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanDeliveries(rows)
}

func (s *SQLiteStore) ListDeliveriesByWebhook(ctx context.Context, webhookID string, limit, offset int) ([]*webhook.Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at
		FROM deliveries WHERE webhook_id = ? ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		webhookID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanDeliveries(rows)
}

func (s *SQLiteStore) ListDeliveriesByStatus(ctx context.Context, status webhook.DeliveryStatus, limit, offset int) ([]*webhook.Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at
		FROM deliveries WHERE status = ? ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		string(status), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanDeliveries(rows)
}

func (s *SQLiteStore) GetPendingDeliveries(ctx context.Context, before time.Time, limit int) ([]*webhook.Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at
		FROM deliveries
		WHERE status IN ('pending', 'failed')
			AND (next_attempt_at IS NULL OR next_attempt_at <= ?)
		ORDER BY created_at ASC LIMIT ?`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanDeliveries(rows)
}

func (s *SQLiteStore) GetDeadLetterDeliveries(ctx context.Context, limit, offset int) ([]*webhook.Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, webhook_id, event_id, status, attempts, max_attempts,
			last_attempt_at, next_attempt_at, last_status_code, last_error, last_latency_ms,
			delivered_at, created_at, updated_at
		FROM deliveries WHERE status = 'dead' ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return s.scanDeliveries(rows)
}

func (s *SQLiteStore) scanDelivery(row *sql.Row) (*webhook.Delivery, error) {
	var d webhook.Delivery
	var status string

	err := row.Scan(
		&d.ID, &d.WebhookID, &d.EventID, &status, &d.Attempts, &d.MaxAttempts,
		&d.LastAttemptAt, &d.NextAttemptAt, &d.LastStatusCode, &d.LastError, &d.LastLatencyMs,
		&d.DeliveredAt, &d.CreatedAt, &d.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	d.Status = webhook.DeliveryStatus(status)
	return &d, nil
}

func (s *SQLiteStore) scanDeliveries(rows *sql.Rows) ([]*webhook.Delivery, error) {
	var deliveries []*webhook.Delivery
	for rows.Next() {
		var d webhook.Delivery
		var status string

		err := rows.Scan(
			&d.ID, &d.WebhookID, &d.EventID, &status, &d.Attempts, &d.MaxAttempts,
			&d.LastAttemptAt, &d.NextAttemptAt, &d.LastStatusCode, &d.LastError, &d.LastLatencyMs,
			&d.DeliveredAt, &d.CreatedAt, &d.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}

		d.Status = webhook.DeliveryStatus(status)
		deliveries = append(deliveries, &d)
	}
	return deliveries, rows.Err()
}

// Attempt operations

func (s *SQLiteStore) CreateAttempt(ctx context.Context, a *webhook.DeliveryAttempt) error {
	// Truncate response body if too long
	responseBody := a.ResponseBody
	if len(responseBody) > 4096 {
		responseBody = responseBody[:4096] + "... (truncated)"
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO delivery_attempts (id, delivery_id, attempt_num, status_code, response_body, error, latency_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.DeliveryID, a.AttemptNum, a.StatusCode, responseBody, a.Error, a.LatencyMs, a.CreatedAt,
	)
	return err
}

func (s *SQLiteStore) ListAttempts(ctx context.Context, deliveryID string) ([]*webhook.DeliveryAttempt, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, delivery_id, attempt_num, status_code, response_body, error, latency_ms, created_at
		FROM delivery_attempts WHERE delivery_id = ? ORDER BY attempt_num ASC`, deliveryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var attempts []*webhook.DeliveryAttempt
	for rows.Next() {
		var a webhook.DeliveryAttempt
		var responseBody, errStr sql.NullString

		if err := rows.Scan(&a.ID, &a.DeliveryID, &a.AttemptNum, &a.StatusCode,
			&responseBody, &errStr, &a.LatencyMs, &a.CreatedAt); err != nil {
			return nil, err
		}

		a.ResponseBody = responseBody.String
		a.Error = errStr.String
		attempts = append(attempts, &a)
	}
	return attempts, rows.Err()
}

// Helper to check if webhook subscribes to event type
func WebhookSubscribesToEvent(w *webhook.Webhook, eventType string) bool {
	if len(w.Events) == 0 {
		return true // Empty = subscribe to all
	}
	for _, e := range w.Events {
		if e == eventType || strings.HasPrefix(eventType, e+".") {
			return true
		}
	}
	return false
}

