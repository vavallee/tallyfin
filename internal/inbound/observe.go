package inbound

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// routeMetrics are labelled from the route table only, so a caller cannot
// create time series or put its own text into them.
type routeMetrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

var methods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

func newRouteMetrics(registry prometheus.Registerer) (routeMetrics, error) {
	m := routeMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tallyfin_http_requests_total", Help: "Requests answered, by route and status.",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "tallyfin_http_request_duration_seconds", Help: "Time to answer a request.",
		}, []string{"method", "route"}),
	}
	if registry == nil {
		return m, nil
	}
	return m, errors.Join(registry.Register(m.requests), registry.Register(m.duration))
}

// observe counts every request, and writes one line for it at debug level.
// The line names the route, not the path.
func (rt *Router) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		method, route := r.Method, rt.match(r).Path
		if !slices.Contains(methods, method) {
			method = "other"
		}
		if route == "" {
			route = "unmatched"
		}
		defer func() {
			status, took := started(w), time.Since(start)
			if status == 0 {
				status = http.StatusOK // what net/http sends for no answer
			}
			rt.metrics.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
			rt.metrics.duration.WithLabelValues(method, route).Observe(took.Seconds())
			rt.cfg.Logger.Debug("request", "request_id", RequestID(r.Context()),
				"method", method, "route", route, "status", status, "duration_ms", took.Milliseconds())
		}()
		next.ServeHTTP(w, r)
	})
}
