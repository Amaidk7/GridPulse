package connector

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/alerts"
	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/outbox"
)

var ErrUnknownConnector = errors.New("unknown connector")

type Repo struct{ db *pgxpool.Pool }

func NewRepo(db *pgxpool.Pool) *Repo { return &Repo{db: db} }

type Change struct {
	Old      string
	New      string
	Expected bool
	Changed  bool
	Stale    bool
}

func (r *Repo) ApplyStatus(ctx context.Context, tenantID, stationID uuid.UUID, connectorNo int,
	newStatus, errorCode string, occurredAt time.Time) (Change, error) {

	var ch Change
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var id uuid.UUID
		var oldStatus, oldErr string
		var updatedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT id, status, error_code, status_updated_at
			FROM connectors
			WHERE station_id = $1 AND connector_no = $2
			FOR UPDATE`, stationID, connectorNo).Scan(&id, &oldStatus, &oldErr, &updatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownConnector
		}
		if err != nil {
			return err
		}

		if updatedAt != nil && occurredAt.Before(*updatedAt) {
			ch = Change{Old: oldStatus, New: oldStatus, Expected: true, Stale: true}
			return nil
		}

		expected, err := CheckTransition(oldStatus, newStatus)
		if err != nil {
			return err
		}
		ch = Change{
			Old: oldStatus, New: newStatus, Expected: expected,
			Changed: oldStatus != newStatus || oldErr != errorCode,
		}

		if !ch.Changed {
			// Same Faulted status dobara aaya: wahi alert, occurrences badhao
			if newStatus == "Faulted" {
				return raiseFault(ctx, tx, tenantID, stationID, id, connectorNo, errorCode, occurredAt)
			}
			return nil
		}

		if _, err := tx.Exec(ctx, `
			UPDATE connectors
			SET status = $2, error_code = $3, status_updated_at = $4
			WHERE id = $1`, id, newStatus, errorCode, occurredAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO connector_status_history
			    (connector_id, station_id, old_status, new_status, error_code, expected, occurred_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			id, stationID, oldStatus, newStatus, errorCode, expected, occurredAt); err != nil {
			return err
		}
		if err := outbox.Insert(ctx, tx, outbox.Event{
			Topic:         events.TopicConnectorStatus,
			Key:           stationID.String() + ":" + id.String(),
			TenantID:      tenantID,
			AggregateType: "connector",
			AggregateID:   id,
			EventType:     events.ConnectorStatusChanged,
			OccurredAt:    occurredAt,
			Payload: events.ConnectorStatusChangedPayload{
				StationID:   stationID.String(),
				ConnectorID: id.String(),
				ConnectorNo: connectorNo,
				OldStatus:   oldStatus,
				NewStatus:   newStatus,
				ErrorCode:   errorCode,
				Expected:    expected,
			},
		}); err != nil {
			return err
		}

		if newStatus == "Faulted" {
			return raiseFault(ctx, tx, tenantID, stationID, id, connectorNo, errorCode, occurredAt)
		}
		if oldStatus == "Faulted" {
			// Connector theek ho gaya: iske fault alerts resolve karo
			_, err := alerts.ResolveForConnector(ctx, tx, id)
			return err
		}
		return nil
	})
	return ch, err
}

func raiseFault(ctx context.Context, tx pgx.Tx, tenantID, stationID, connID uuid.UUID,
	connectorNo int, errorCode string, at time.Time) error {

	code := errorCode
	if code == "NoError" {
		code = "Faulted"
	}
	_, err := alerts.Raise(ctx, tx, alerts.Alert{
		TenantID:     tenantID,
		StationID:    stationID,
		ConnectorID:  &connID,
		Kind:         alerts.KindFault,
		Code:         code,
		Severity:     alerts.SeverityFor(code),
		Message:      fmt.Sprintf("connector %d reported %s", connectorNo, code),
		OccurredAt:   at,
		CountRepeats: true,
	})
	return err
}
