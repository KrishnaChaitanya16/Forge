package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	webhookEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_webhook_events_total",
		Help: "GitHub webhook events received, by type.",
	}, []string{"event"}) // push | pull_request | pull_request_review | check_suite | workflow_run | unknown

	webhookSignatureErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "forge_webhook_signature_errors_total",
		Help: "Webhook requests rejected due to invalid HMAC signature.",
	})

	predictiveWakes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_webhook_predictive_wakes_total",
		Help: "Predictive wake-ups triggered by webhook events, by source event.",
	}, []string{"event"})

	driftChecks = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_webhook_drift_checks_total",
		Help: "Drift checks run against the GitHub compare API, by result.",
	}, []string{"result"}) // stale | clean | error

	headSHAUpdates = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "forge_webhook_head_sha_updates_total",
		Help: "Number of headSHA status patches written from push events.",
	})
)

func init() {
	ctrlmetrics.Registry.MustRegister(
		webhookEvents,
		webhookSignatureErrors,
		predictiveWakes,
		driftChecks,
		headSHAUpdates,
	)
}

// RecordWebhookEvent increments the event counter for the given GitHub event type.
func RecordWebhookEvent(eventType string) { webhookEvents.WithLabelValues(eventType).Inc() }

// RecordWebhookSignatureError increments the HMAC rejection counter.
func RecordWebhookSignatureError() { webhookSignatureErrors.Inc() }

// RecordPredictiveWakeTriggered counts a predictive wake by source event type.
func RecordPredictiveWakeTriggered(eventType string) {
	predictiveWakes.WithLabelValues(eventType).Inc()
}

// RecordDriftCheck counts a drift check result. result: stale | clean | error
func RecordDriftCheck(result string) { driftChecks.WithLabelValues(result).Inc() }

// RecordHeadSHAUpdate counts a headSHA patch from a push event.
func RecordHeadSHAUpdate() { headSHAUpdates.Inc() }
