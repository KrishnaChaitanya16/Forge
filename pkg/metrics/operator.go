// Package metrics registers Forge's Prometheus metrics.
//
// operator.go holds the operator-side metrics. Labels are bounded: no label may
// ever carry an environment name, PR number, repository or user, because that
// creates one time series per PR.
package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	hibernations = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_hibernations_total", Help: "Hibernations by type (warm|deep).",
	}, []string{"type"})
	terminations = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_terminations_total", Help: "Terminations by reason (ttl|pr_closed|manual).",
	}, []string{"reason"})
	provisioningFailures = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_provisioning_failures_total", Help: "Provisioning failures by reason.",
	}, []string{"reason"})
	restorationFailures = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_restoration_failures_total", Help: "Restoration failures by reason.",
	}, []string{"reason"})
	provisioningDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "forge_provisioning_duration_seconds", Help: "Time from acceptance to ACTIVE.",
		Buckets: []float64{5, 10, 20, 30, 60, 120, 300, 600},
	}, []string{"result"})
	restorationDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "forge_restoration_duration_seconds", Help: "Time from RESTORING to ACTIVE.",
		Buckets: []float64{1, 2, 5, 10, 20, 30, 60},
	}, []string{"from", "result"})
	predictiveWakeups = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "forge_predictive_wakeups_total", Help: "Predictive wake outcomes (hit|miss).",
	}, []string{"result"})
	environments = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "forge_environments", Help: "Environments by lifecycle state.",
	}, []string{"state"})
)

func init() {
	ctrlmetrics.Registry.MustRegister(hibernations, terminations, provisioningFailures,
		restorationFailures, provisioningDuration, restorationDuration, environments, predictiveWakeups)
}

// RecordHibernation counts a hibernation. hibType: warm|deep.
func RecordHibernation(hibType string) { hibernations.WithLabelValues(hibType).Inc() }

// RecordTermination counts a termination. reason: ttl|pr_closed|manual.
func RecordTermination(reason string) { terminations.WithLabelValues(reason).Inc() }

// RecordProvisioningFailure counts a provisioning failure. reason: timeout|image_pull|quota|other.
func RecordProvisioningFailure(reason string) { provisioningFailures.WithLabelValues(reason).Inc() }

// RecordRestorationFailure counts a restoration failure.
func RecordRestorationFailure(reason string) { restorationFailures.WithLabelValues(reason).Inc() }

// RecordProvisioningDuration observes provisioning time. result: success|timeout.
func RecordProvisioningDuration(result string, d time.Duration) {
	provisioningDuration.WithLabelValues(result).Observe(d.Seconds())
}

// RecordRestoration observes restoration time. from: warm|deep; result: success|timeout.
func RecordRestoration(from, result string, d time.Duration) {
	restorationDuration.WithLabelValues(from, result).Observe(d.Seconds())
}

// SetEnvironmentsByState sets the gauge for one lifecycle state.
func SetEnvironmentsByState(state string, n float64) { environments.WithLabelValues(state).Set(n) }

// RecordPredictiveWake counts a predictive wake outcome once its result is known. result: hit|miss.
func RecordPredictiveWake(result string) { predictiveWakeups.WithLabelValues(result).Inc() }
