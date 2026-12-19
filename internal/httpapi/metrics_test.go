package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/Amaidk7/gridpulse/internal/metrics"
)

// Teen alag station codes ki request = metrics mein EK hi series (route pattern), teen nahi.
func TestHTTPMetricsUseRoutePatternNotURL(t *testing.T) {
	mux := instrumentedMux{http.NewServeMux()}
	mux.HandleFunc("GET /things/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	for _, id := range []string{"a", "b", "c"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/things/"+id, nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("unexpected status %d", rec.Code)
		}
	}
	got := testutil.ToFloat64(metrics.HTTPRequests.WithLabelValues("GET", "GET /things/{id}", "204"))
	if got != 3 {
		t.Fatalf("expected one series counting 3 requests, got %v", got)
	}
}
