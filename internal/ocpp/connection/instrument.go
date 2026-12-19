package connection

import (
	"bytes"
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
	"github.com/Amaidk7/gridpulse/internal/station"
	"github.com/Amaidk7/gridpulse/internal/tracing"
)

// instrumentedCall HandleCall ko span aur metrics ke saath chalata hai. Handler ke andar jo bhi
// outbox.Insert hota hai wo is span ka traceparent save karta hai: yahi trace ki shuruaat hai.
func (s *Server) instrumentedCall(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	action := metrics.ActionLabel(f.Action) // unbounded input se label nahi banta
	ctx, span := tracing.Tracer().Start(ctx, "ocpp."+action,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(
			attribute.String("station.code", st.Code), // traces mein high-cardinality theek hai
			attribute.String("ocpp.action", f.Action),
			attribute.String("ocpp.message_id", f.ID)))
	defer span.End()

	started := time.Now()
	resp := s.Handler.HandleCall(ctx, st, f)

	result := "ok"
	if bytes.HasPrefix(resp, []byte("[4,")) { // CALLERROR
		result = "error"
		span.SetStatus(codes.Error, "CALLERROR")
	}
	metrics.OCPPMessages.WithLabelValues(action, result).Inc()
	metrics.OCPPMessageDuration.WithLabelValues(action).Observe(time.Since(started).Seconds())
	return resp
}
