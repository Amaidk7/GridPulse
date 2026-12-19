package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// Har SQL statement (COMMIT samet) ka time. Service ka naam Prometheus ke "job" label se milta hai.
	DBQueryDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "db_query_duration_seconds", Help: "Duration of each SQL statement.", Buckets: latencyBuckets})

	// Connection kyon band hua jab station ne hadd paar ki: rate_limit, invalid_frames, binary_frame
	OCPPPolicyCloses = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ocpp_policy_closes_total", Help: "Connections closed by the server for policy reasons."}, []string{"reason"})
)
