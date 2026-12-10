package metrics

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gorm.io/gorm"
)

var (
	requestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "learnsteer_http_requests_total",
		Help: "Total HTTP requests.",
	}, []string{"method", "route", "status"})

	requestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "learnsteer_http_request_duration_seconds",
		Help:    "HTTP request latency.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	}, []string{"method", "route"})

	inFlight = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "learnsteer_http_requests_in_flight",
		Help: "Requests currently being served.",
	})
)

// Init registers custom collectors. Go runtime + process metrics are already
// registered on the default registry by client_golang.
func Init(db *gorm.DB) {
	prometheus.MustRegister(requestsTotal, requestDuration, inFlight)
	if db != nil {
		if sqlDB, err := db.DB(); err == nil {
			// exposes go_sql_open_connections, go_sql_in_use_connections, ...
			prometheus.MustRegister(collectors.NewDBStatsCollector(sqlDB, "main"))
		}
	}
}

// Middleware records request count, latency and in-flight gauge.

func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == "/metrics" {
			c.Next()
			return
		}

		start := time.Now()
		inFlight.Inc()
		defer inFlight.Dec()

		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}

		method := c.Request.Method
		status := strconv.Itoa(c.Writer.Status())

		requestsTotal.WithLabelValues(method, route, status).Inc()
		requestDuration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())
	}
}


// Handler serves /metrics, protected by a bearer token (METRICS_TOKEN)
// because the backend ingress is public.
func Handler() gin.HandlerFunc {
	h := promhttp.Handler()
	return func(c *gin.Context) {
		token := os.Getenv("METRICS_TOKEN")
		want := "Bearer " + token
		got := c.GetHeader("Authorization")
		if token == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(c.Writer, c.Request)
	}
}