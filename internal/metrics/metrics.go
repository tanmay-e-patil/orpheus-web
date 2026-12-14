package metrics

import (
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Fine-grained sub-5ms buckets so a p99 < 5ms objective is observable.
var latencyBuckets = []float64{0.0005, 0.001, 0.002, 0.003, 0.004, 0.005, 0.0075, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

var (
	DeletionPending       = prometheus.NewGauge(prometheus.GaugeOpts{Name: "orpheus_deletion_pending", Help: "Unfinished deletion jobs, including published jobs awaiting cleanup or DLQ repair."})
	DeletionOldestCreated = prometheus.NewGauge(prometheus.GaugeOpts{Name: "orpheus_deletion_oldest_created_timestamp_seconds", Help: "Creation timestamp of oldest unfinished deletion job; zero when empty."})
	OutboxPending         = prometheus.NewGauge(prometheus.GaugeOpts{Name: "orpheus_outbox_pending", Help: "Unpublished, unfinished song jobs at the last dispatcher wake-up."})
	OutboxOldestCreated   = prometheus.NewGauge(prometheus.GaugeOpts{Name: "orpheus_outbox_oldest_created_timestamp_seconds", Help: "Creation timestamp of oldest unpublished song job; zero when empty."})

	HTTPRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "orpheus_http_request_duration_seconds",
		Help:    "HTTP request duration in seconds.",
		Buckets: latencyBuckets,
	}, []string{"method", "route", "status"})

	// Streaming routes (audio) spend most of their duration transferring the body,
	// so latency SLOs use time to first byte instead of total duration.
	HTTPTimeToFirstByte = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "orpheus_http_time_to_first_byte_seconds",
		Help:    "Time from request start until response headers are written.",
		Buckets: latencyBuckets,
	}, []string{"method", "route", "status"})

	HTTPRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "orpheus_http_requests_total",
		Help: "HTTP requests served.",
	}, []string{"method", "route", "status"})

	LibraryCacheRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "orpheus_library_cache_requests_total",
		Help: "Library page requests by cache outcome (hit, or the reason for falling back to PostgreSQL).",
	}, []string{"result"})

	LibraryCacheReloadDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "orpheus_library_cache_reload_duration_seconds",
		Help:    "Duration of library cache reloads from PostgreSQL.",
		Buckets: latencyBuckets,
	}, []string{"part"})

	PlaybackStartDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "orpheus_playback_start_duration_seconds",
		Help:    "Time from a play request until audio starts playing, measured in the browser.",
		Buckets: []float64{0.05, 0.1, 0.2, 0.3, 0.5, 0.75, 1, 1.5, 2, 3, 5, 10, 30},
	}, []string{"trigger", "prefetched"})

	QueuePublishTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "orpheus_queue_publish_total",
		Help: "RabbitMQ publish attempts.",
	}, []string{"queue", "result"})
)

func init() {
	prometheus.MustRegister(HTTPRequestDuration, PlaybackStartDuration, HTTPTimeToFirstByte, LibraryCacheRequests, LibraryCacheReloadDuration, HTTPRequestsTotal, QueuePublishTotal, OutboxPending, OutboxOldestCreated, DeletionPending, DeletionOldestCreated)
}

type httpMetricKey struct {
	method string
	route  string
	status int
}

type httpMetricObservers struct {
	total prometheus.Counter
	dur   prometheus.Observer
	ttfb  prometheus.Observer
}

var (
	httpMetricCache   sync.Map // httpMetricKey -> httpMetricObservers
	libraryCacheHit   = LibraryCacheRequests.WithLabelValues("hit")
	libraryCacheStale = LibraryCacheRequests.WithLabelValues("stale")
)

func ObserveHTTPRequest(method, route string, status int, duration, timeToFirstByte time.Duration) {
	if route == "" {
		route = "unknown"
	}
	key := httpMetricKey{method: method, route: route, status: status}
	var obs httpMetricObservers
	if v, ok := httpMetricCache.Load(key); ok {
		obs = v.(httpMetricObservers)
	} else {
		statusText := strconv.Itoa(status)
		obs = httpMetricObservers{
			total: HTTPRequestsTotal.WithLabelValues(method, route, statusText),
			dur:   HTTPRequestDuration.WithLabelValues(method, route, statusText),
			ttfb:  HTTPTimeToFirstByte.WithLabelValues(method, route, statusText),
		}
		httpMetricCache.Store(key, obs)
	}
	obs.total.Inc()
	obs.dur.Observe(duration.Seconds())
	obs.ttfb.Observe(timeToFirstByte.Seconds())
}

func ObserveQueuePublish(queue, result string) {
	QueuePublishTotal.WithLabelValues(queue, result).Inc()
}

func ObserveLibraryCache(result string) {
	switch result {
	case "hit":
		libraryCacheHit.Inc()
	case "stale":
		libraryCacheStale.Inc()
	default:
		LibraryCacheRequests.WithLabelValues(result).Inc()
	}
}

func ObserveLibraryCacheReload(part string, duration time.Duration) {
	LibraryCacheReloadDuration.WithLabelValues(part).Observe(duration.Seconds())
}

func ObservePlaybackStart(trigger string, prefetched bool, duration time.Duration) {
	PlaybackStartDuration.WithLabelValues(trigger, strconv.FormatBool(prefetched)).Observe(duration.Seconds())
}
