package alerts

import (
	"context"
	"errors"
	"time"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	KindFault           = "fault"
	KindHeartbeatMissed = "heartbeat_missed"
	KindStaleSession    = "stale_session"
	KindReconnectStorm  = "reconnect_storm"
)

type Alert struct {
	TenantID    uuid.UUID
	StationID   uuid.UUID
	ConnectorID *uuid.UUID // nil = poore station ka alert
	Kind        string
	Code        string
	Severity    string
	Message     string
	OccurredAt  time.Time
	// CountRepeats: true = open alert ho to occurrences badhao (fault ke liye).
	// false = open alert ho to chup raho (monitor har 10s chalta hai, spam nahi chahiye).
	CountRepeats bool
}

type RaiseResult struct {
	ID          uuid.UUID // uuid.Nil agar kuch nahi hua (CountRepeats=false aur alert pehle se open)
	Created     bool
	Occurrences int
}

// SeverityFor OCPP errorCode ko severity deta hai.
func SeverityFor(code string) string {
	switch code {
	case "GroundFailure", "OverCurrentFailure", "OverVoltage", "UnderVoltage",
		"HighTemperature", "PowerSwitchFailure":
		return "critical"
	case "ConnectorLockFailure", "EVCommunicationError", "PowerMeterFailure",
		"ReaderFailure", "InternalError", "ResetFailure":
		return "major"
	default:
		return "warning"
	}
}

// ScopeKey: grouping ki key. SQL mein (station::text || ':' || connector::text || ':' || code) jaisi hi.
func ScopeKey(stationID uuid.UUID, connectorID *uuid.UUID, code string) string {
	conn := "-"
	if connectorID != nil {
		conn = connectorID.String()
	}
	return stationID.String() + ":" + conn + ":" + code
}

// Raise alert banata hai (ya repeat count badhata hai). tx wahi honi chahiye jisme
// triggering change ho raha hai.
func Raise(ctx context.Context, tx pgx.Tx, a Alert) (RaiseResult, error) {
	if a.OccurredAt.IsZero() {
		a.OccurredAt = time.Now().UTC()
	}
	scope := ScopeKey(a.StationID, a.ConnectorID, a.Code)

	var res RaiseResult
	var err error
	if a.CountRepeats {
		err = tx.QueryRow(ctx, `
			INSERT INTO fault_alerts
			    (tenant_id, station_id, connector_id, kind, code, severity, message,
			     scope_key, opened_at, last_occurred_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
			ON CONFLICT (scope_key) WHERE resolved_at IS NULL
			DO UPDATE SET occurrences = fault_alerts.occurrences + 1,
			              last_occurred_at = EXCLUDED.last_occurred_at,
			              message = EXCLUDED.message
			RETURNING id, occurrences, (xmax = 0)`,
			a.TenantID, a.StationID, a.ConnectorID, a.Kind, a.Code, a.Severity,
			a.Message, scope, a.OccurredAt).Scan(&res.ID, &res.Occurrences, &res.Created)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO fault_alerts
			    (tenant_id, station_id, connector_id, kind, code, severity, message,
			     scope_key, opened_at, last_occurred_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
			ON CONFLICT (scope_key) WHERE resolved_at IS NULL DO NOTHING
			RETURNING id, occurrences`,
			a.TenantID, a.StationID, a.ConnectorID, a.Kind, a.Code, a.Severity,
			a.Message, scope, a.OccurredAt).Scan(&res.ID, &res.Occurrences)
		if errors.Is(err, pgx.ErrNoRows) {
			return RaiseResult{}, nil // pehle se open hai
		}
		res.Created = true
	}
	if err != nil {
		return RaiseResult{}, err
	}
	if res.Created {
		metrics.AlertsRaised.WithLabelValues(a.Kind, a.Severity).Inc()
	}
	return res, outbox.Insert(ctx, tx, outbox.Event{
		Topic:         events.TopicStationFault,
		Key:           a.StationID.String(),
		TenantID:      a.TenantID,
		AggregateType: "alert",
		AggregateID:   res.ID,
		EventType:     events.StationFaultDetected,
		OccurredAt:    a.OccurredAt,
		Payload: events.FaultDetectedPayload{
			AlertID:     res.ID.String(),
			StationID:   a.StationID.String(),
			ConnectorID: uuidPtrString(a.ConnectorID),
			Kind:        a.Kind,
			Code:        a.Code,
			Severity:    a.Severity,
			Message:     a.Message,
			Occurrences: res.Occurrences,
			Created:     res.Created,
		},
	})
}

// ResolveForConnector connector ke saare open FAULT alerts resolve karta hai
// (jab connector Faulted se bahar aaye).
func ResolveForConnector(ctx context.Context, tx pgx.Tx, connectorID uuid.UUID) (int, error) {
	return ResolveWhere(ctx, tx, "connector_id = $1 AND kind = 'fault'", connectorID)
}

// ResolveWhere un open alerts ko resolve karta hai jo `where` condition se match karein,
// aur har ek ke liye FaultResolved event likhta hai.
// DHYAN: `where` hamesha hamara apna likha SQL hona chahiye, kabhi user input nahi.
func ResolveWhere(ctx context.Context, tx pgx.Tx, where string, args ...any) (int, error) {
	rows, err := tx.Query(ctx, `
		UPDATE fault_alerts SET resolved_at = now()
		WHERE resolved_at IS NULL AND (`+where+`)
		RETURNING id, tenant_id, station_id, connector_id, kind, code, resolved_at`, args...)
	if err != nil {
		return 0, err
	}

	type resolved struct {
		id, tenantID, stationID uuid.UUID
		connectorID             *uuid.UUID
		kind, code              string
		at                      time.Time
	}
	var all []resolved
	for rows.Next() {
		var r resolved
		if err := rows.Scan(&r.id, &r.tenantID, &r.stationID, &r.connectorID, &r.kind, &r.code, &r.at); err != nil {
			rows.Close()
			return 0, err
		}
		all = append(all, r)
	}
	rows.Close() // events likhne se PEHLE rows band karna zaroori hai (ek tx par ek hi query chalti hai)
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, r := range all {
		if err := outbox.Insert(ctx, tx, outbox.Event{
			Topic:         events.TopicStationFault,
			Key:           r.stationID.String(),
			TenantID:      r.tenantID,
			AggregateType: "alert",
			AggregateID:   r.id,
			EventType:     events.FaultResolved,
			OccurredAt:    r.at,
			Payload: events.FaultResolvedPayload{
				AlertID:     r.id.String(),
				StationID:   r.stationID.String(),
				ConnectorID: uuidPtrString(r.connectorID),
				Kind:        r.kind,
				Code:        r.code,
				ResolvedAt:  r.at.UTC(),
			},
		}); err != nil {
			return 0, err
		}
	}
	return len(all), nil
}

func uuidPtrString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}
