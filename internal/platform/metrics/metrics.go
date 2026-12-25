// Package metrics exposes the Prometheus metrics used by the Grafana
// dashboard and alert rules.
package metrics

import (
	"crypto/subtle"
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Path is the scrape endpoint. Requests to it are not counted.
const Path = "/metrics"

var (
	requests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "learnsteer_http_requests_total",
		Help: "Total HTTP requests.",
	}, []string{"method", "route", "status"})

	duration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "learnsteer_http_request_duration_seconds",
		Help:    "HTTP request duration in seconds.",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 1.5, 2.5, 5, 10},
	}, []string{"method", "route"})

	inFlight = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "learnsteer_http_requests_in_flight",
		Help: "HTTP requests currently being served.",
	})
)

// Middleware records every request. Add it before any route is registered.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == Path {
			c.Next()
			return
		}
		start := time.Now()
		inFlight.Inc()

		finished := false
		defer func() {
			inFlight.Dec()
			// The route pattern, not the raw URL, keeps label values bounded.
			route := c.FullPath()
			if route == "" {
				route = "unmatched"
			}
			status := c.Writer.Status()
			if !finished { // a handler panicked; gin.Recovery will send 500
				status = http.StatusInternalServerError
			}
			method := c.Request.Method
			switch method {
			case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
			default:
				method = "OTHER"
			}
			requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
			duration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())
		}()

		c.Next()
		finished = true
	}
}

// RegisterDB exports connection pool stats (go_sql_*) for one database.
func RegisterDB(db *sql.DB, name string) {
	prometheus.MustRegister(collectors.NewDBStatsCollector(db, name))
}

// Handler serves the metrics to callers that send "Authorization: Bearer <token>".
// With an empty token the endpoint is disabled.
func Handler(token string) gin.HandlerFunc {
	// Compression is left to the app's gzip middleware; doing it here as well
	// would compress the response twice and break the scrape.
	h := promhttp.HandlerFor(prometheus.DefaultGatherer, promhttp.HandlerOpts{DisableCompression: true})
	want := []byte("Bearer " + token)
	return func(c *gin.Context) {
		if token == "" {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), want) != 1 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(c.Writer, c.Request)
	}
}
