package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	SilentPodsTotal    prometheus.Gauge
	SilentPodInfo      *prometheus.GaugeVec
	LastLogAgeSeconds  *prometheus.GaugeVec
	LastCheckTimestamp prometheus.Gauge
	CheckDuration      prometheus.Histogram
	CheckErrors        prometheus.Counter
	PodsRestarted      prometheus.Counter
}

func New(registry prometheus.Registerer) *Metrics {
	m := &Metrics{
		SilentPodsTotal: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "silent_pod_total",
			Help: "Total number of pods that have not emitted logs in the silence window",
		}),
		SilentPodInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "silent_pod_info",
			Help: "Per-pod silence status (1=silent, 0=active)",
		}, []string{"pod", "namespace", "container"}),
		LastLogAgeSeconds: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "pod_last_log_age_seconds",
			Help: "Seconds since the last log line was emitted",
		}, []string{"pod", "namespace", "container"}),
		LastCheckTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "silent_pod_check_last_run_timestamp",
			Help: "Unix timestamp of the last successful check",
		}),
		CheckDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "silent_pod_check_duration_seconds",
			Help:    "Duration of pod silence check",
			Buckets: prometheus.DefBuckets,
		}),
		CheckErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "silent_pod_check_errors_total",
			Help: "Total number of check errors",
		}),
		PodsRestarted: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "silent_pod_restarts_total",
			Help: "Total number of pods restarted due to silence",
		}),
	}

	registry.MustRegister(
		m.SilentPodsTotal,
		m.SilentPodInfo,
		m.LastLogAgeSeconds,
		m.LastCheckTimestamp,
		m.CheckDuration,
		m.CheckErrors,
		m.PodsRestarted,
	)

	return m
}

func (m *Metrics) Reset() {
	m.SilentPodInfo.Reset()
	m.LastLogAgeSeconds.Reset()
}

func (m *Metrics) SetSilent(pod, namespace, container string) {
	m.SilentPodInfo.WithLabelValues(pod, namespace, container).Set(1)
}

func (m *Metrics) SetActive(pod, namespace, container string) {
	m.SilentPodInfo.WithLabelValues(pod, namespace, container).Set(0)
}

func (m *Metrics) SetLastLogAge(pod, namespace, container string, ageSeconds float64) {
	m.LastLogAgeSeconds.WithLabelValues(pod, namespace, container).Set(ageSeconds)
}
