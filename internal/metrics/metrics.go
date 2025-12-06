package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// EventsIngested tracks total events received
	EventsIngested = promauto.NewCounter(prometheus.CounterOpts{
		Name: "postbird_events_ingested_total",
		Help: "Total number of events ingested",
	})

	// DeliveriesCreated tracks total deliveries created
	DeliveriesCreated = promauto.NewCounter(prometheus.CounterOpts{
		Name: "postbird_deliveries_created_total",
		Help: "Total number of deliveries created",
	})

	// DeliveriesSucceeded tracks successful deliveries
	DeliveriesSucceeded = promauto.NewCounter(prometheus.CounterOpts{
		Name: "postbird_deliveries_succeeded_total",
		Help: "Total number of successful deliveries",
	})

	// DeliveriesFailed tracks failed deliveries
	DeliveriesFailed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "postbird_deliveries_failed_total",
		Help: "Total number of failed deliveries (moved to DLQ)",
	})

	// DeliveryRetries tracks retry attempts
	DeliveryRetries = promauto.NewCounter(prometheus.CounterOpts{
		Name: "postbird_delivery_retries_total",
		Help: "Total number of delivery retry attempts",
	})

	// DeliveryLatency tracks delivery latency distribution
	DeliveryLatency = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "postbird_delivery_latency_seconds",
		Help:    "Delivery latency in seconds",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	}, []string{"status"})

	// QueueSize tracks current queue size
	QueueSize = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "postbird_queue_size",
		Help: "Current number of jobs in the queue",
	})

	// WebhooksActive tracks active webhooks
	WebhooksActive = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "postbird_webhooks_active",
		Help: "Number of active webhooks",
	})

	// HTTPRequestsTotal tracks HTTP requests
	HTTPRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "postbird_http_requests_total",
		Help: "Total HTTP requests",
	}, []string{"method", "path", "status"})

	// HTTPRequestDuration tracks HTTP request duration
	HTTPRequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "postbird_http_request_duration_seconds",
		Help:    "HTTP request duration in seconds",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "path"})
)

// RecordDeliveryAttempt records a delivery attempt
func RecordDeliveryAttempt(success bool, latencySeconds float64) {
	status := "success"
	if !success {
		status = "failure"
	}
	DeliveryLatency.WithLabelValues(status).Observe(latencySeconds)
}

