package monitor

import (
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	// RequestCount counts proxied requests per backend and response status code
	RequestCount = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "load_balancer_requests_total",
			Help: "Total number of requests received by the load balancer",
		},
		[]string{"server", "code"},
	)

	// RequestDuration tracks proxied request latency per backend
	RequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "load_balancer_request_duration_seconds",
			Help:    "Duration of requests proxied by the load balancer",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"server"},
	)

	// BackendUp reports backend health (1 = healthy, 0 = unhealthy)
	BackendUp = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "load_balancer_backend_up",
			Help: "Whether the backend is considered healthy (1) or not (0)",
		},
		[]string{"server"},
	)

	// NoBackendCount counts requests rejected because no healthy backend was available
	NoBackendCount = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "load_balancer_no_backend_total",
			Help: "Requests rejected because no healthy backend was available",
		},
	)
)

func init() {
	prometheus.MustRegister(RequestCount, RequestDuration, BackendUp, NoBackendCount)
}

// RecordRequest records a completed request to a backend
func RecordRequest(server string, code int, duration time.Duration) {
	RequestCount.WithLabelValues(server, strconv.Itoa(code)).Inc()
	RequestDuration.WithLabelValues(server).Observe(duration.Seconds())
}

// SetBackendUp records the health state of a backend
func SetBackendUp(server string, up bool) {
	v := 0.0
	if up {
		v = 1
	}
	BackendUp.WithLabelValues(server).Set(v)
}

// RemoveBackend deletes all metrics series for a backend that left the pool
func RemoveBackend(server string) {
	BackendUp.DeleteLabelValues(server)
	RequestDuration.DeleteLabelValues(server)
	RequestCount.DeletePartialMatch(prometheus.Labels{"server": server})
}

// RecordNoBackend records a request that could not be served
func RecordNoBackend() {
	NoBackendCount.Inc()
}
