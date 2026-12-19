package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Amaidk7/gridpulse/internal/metrics"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wrote {
		s.status, s.wrote = http.StatusOK, true
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// instrument route ke PATTERN (jaise "GET /api/v1/stations/{code}") se metrics banata hai,
// asli URL se nahi: nahi to har station code ki alag series ban jati.
func instrument(route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		metrics.HTTPRequests.WithLabelValues(r.Method, route, strconv.Itoa(rec.status)).Inc()
		metrics.HTTPDuration.WithLabelValues(r.Method, route).Observe(time.Since(start).Seconds())
	})
}

// instrumentedMux http.ServeMux ko lapetta hai: jo bhi route register ho, apne aap instrument ho jata hai.
type instrumentedMux struct{ *http.ServeMux }

func (m instrumentedMux) Handle(pattern string, h http.Handler) {
	m.ServeMux.Handle(pattern, instrument(pattern, h))
}

func (m instrumentedMux) HandleFunc(pattern string, f func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(f))
}
