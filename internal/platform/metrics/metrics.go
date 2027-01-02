// Package metrics exposes the Prometheus metrics used by the Grafana
// dashboard and alert rules.
package metrics

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"log"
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

	// Analytics metrics
	analyticsTotal = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "learnsteer_events", Help: "Rows per window (today, 7d, all).",
	}, []string{"metric", "window"})
	analyticsUsers = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "learnsteer_unique_users", Help: "Distinct users per window.",
	}, []string{"metric", "window"})
	analyticsDaily = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "learnsteer_daily", Help: "Rows per day, last 14 days.",
	}, []string{"metric", "day"})
	analyticsDailyUsers = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "learnsteer_daily_users", Help: "Distinct users per day, last 14 days.",
	}, []string{"metric", "day"})
	analyticsUp = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "learnsteer_analytics_query_up", Help: "1 if the last query worked.",
	}, []string{"metric"})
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
			route := c.FullPath()
			if route == "" {
				route = "unmatched"
			}
			status := c.Writer.Status()
			if !finished {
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

// Sources for analytics metrics. Each query returns (actor, ts).
// "active" and "lessons" are estimates: a lesson keeps only its last watch time.
var sources = map[string]string{
	"signups":     `SELECT id AS actor, created_at AS ts FROM users`,
	"submissions": `SELECT user_id AS actor, created_at AS ts FROM submissions`,
	"questions":   `SELECT user_id AS actor, created_at AS ts FROM lesson_qa`,
	"lessons":     `SELECT user_id AS actor, last_watched_at AS ts FROM user_lesson_progress`,
	"active": `SELECT user_id AS actor, created_at AS ts FROM submissions
		UNION ALL SELECT user_id, last_watched_at FROM user_lesson_progress
		UNION ALL SELECT user_id, created_at FROM lesson_qa`,
}

// StartAnalytics refreshes metrics in the background.
func StartAnalytics(ctx context.Context, db *sql.DB) {
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			for name, src := range sources {
				if err := refresh(ctx, db, name, src); err != nil {
					log.Printf("⚠️ Analytics metric refresh failed for %s: %v", name, err)
					analyticsUp.WithLabelValues(name).Set(0)
				} else {
					analyticsUp.WithLabelValues(name).Set(1)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func refresh(ctx context.Context, db *sql.DB, name, src string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	const midnight = `(date_trunc('day', now() AT TIME ZONE 'Asia/Colombo') AT TIME ZONE 'Asia/Colombo')`
	windows := map[string]string{
		"today": "ts >= " + midnight,
		"7d":    "ts >= " + midnight + " - interval '6 days'",
		"all":   "true",
	}

	for w, cond := range windows {
		var n, u float64
		q := "SELECT count(*), count(DISTINCT actor) FROM (" + src + ") s WHERE " + cond
		if err := db.QueryRowContext(ctx, q).Scan(&n, &u); err != nil {
			return err
		}
		analyticsTotal.WithLabelValues(name, w).Set(n)
		analyticsUsers.WithLabelValues(name, w).Set(u)
	}

	q := `SELECT to_char(d, 'YYYY-MM-DD'), count(s.ts), count(DISTINCT s.actor)
	FROM generate_series((now() AT TIME ZONE 'Asia/Colombo')::date - 13,
	                     (now() AT TIME ZONE 'Asia/Colombo')::date, interval '1 day') d
	LEFT JOIN (` + src + `) s ON (s.ts AT TIME ZONE 'Asia/Colombo')::date = d::date
	GROUP BY d ORDER BY d`
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()

	analyticsDaily.DeletePartialMatch(prometheus.Labels{"metric": name})
	analyticsDailyUsers.DeletePartialMatch(prometheus.Labels{"metric": name})
	for rows.Next() {
		var day string
		var n, u float64
		if err := rows.Scan(&day, &n, &u); err != nil {
			return err
		}
		analyticsDaily.WithLabelValues(name, day).Set(n)
		analyticsDailyUsers.WithLabelValues(name, day).Set(u)
	}
	return rows.Err()
}