package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	gatewayRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_gateway_requests_total",
		Help: "Total HTTP requests handled by the gateway, by outcome.",
	}, []string{"outcome"}) // proxied | woken | 429 | 404 | 410 | 503

	wakeDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "forge_gateway_wake_duration_seconds",
		Help:    "Time from wake trigger to environment becoming ACTIVE.",
		Buckets: []float64{1, 2, 5, 10, 20, 30, 60},
	})

	wakeQueueDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "forge_gateway_wake_queue_depth",
		Help: "Current number of requests waiting for a restoration slot.",
	})

	driftBannerInjections = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "forge_gateway_drift_banner_injections_total",
		Help: "Number of HTML responses that received a drift warning banner.",
	})

	activityPatches = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "forge_gateway_activity_patches_total",
		Help: "Number of lastActivityAt status patches written (after debounce).",
	})
)

func init() {
	ctrlmetrics.Registry.MustRegister(
		gatewayRequests,
		wakeDuration,
		wakeQueueDepth,
		driftBannerInjections,
		activityPatches,
	)
}

// RecordGatewayRequest increments the request counter.
// outcome: proxied | woken | 429 | 404 | 410 | 503
func RecordGatewayRequest(outcome string) { gatewayRequests.WithLabelValues(outcome).Inc() }

// RecordWakeDuration observes how long a reactive wake took.
func RecordWakeDuration(d time.Duration) { wakeDuration.Observe(d.Seconds()) }

// SetWakeQueueDepth sets the current pending restoration count.
func SetWakeQueueDepth(n int) { wakeQueueDepth.Set(float64(n)) }

// RecordDriftBannerInjection counts one drift banner injection.
func RecordDriftBannerInjection() { driftBannerInjections.Inc() }

// RecordActivityPatch counts one debounced lastActivityAt patch.
func RecordActivityPatch() { activityPatches.Inc() }
