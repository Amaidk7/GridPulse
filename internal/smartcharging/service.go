package smartcharging

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/outbox"
)

const (
	profileCommandTimeout = 20 * time.Second
	retryAfterFailure     = 30 * time.Second // reject/fail hua profile itni der baad hi dobara bhejte hain
)

type Service struct {
	DB  *pgxpool.Pool
	Log *slog.Logger
}

func (s *Service) Run(ctx context.Context, interval time.Duration) {
	s.RunOnce(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.RunOnce(ctx)
		}
	}
}

func (s *Service) RunOnce(ctx context.Context) {
	rows, err := s.DB.Query(ctx, `SELECT id FROM sites ORDER BY created_at`)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Error("list sites failed", "err", err)
		}
		return
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			s.Log.Error("scan site failed", "err", err)
			return
		}
		ids = append(ids, id)
	}
	rows.Close()

	for _, id := range ids {
		if err := s.EvaluateSite(ctx, id); err != nil && ctx.Err() == nil {
			s.Log.Error("evaluate site failed", "site", id, "err", err)
		}
	}
}

type sessionRow struct {
	id           uuid.UUID
	stationID    uuid.UUID
	connectorID  uuid.UUID
	txID         int
	connectorNo  int
	maxPowerKW   float64
	priority     int
	prevAllocW   *int64
	prevConstr   *bool
	profileSentW *int64
	profileCmdID *uuid.UUID
	cmdStatus    *string
	cmdFinished  *time.Time
}

func kwToW(kw float64) int64 { return int64(math.Round(kw * 1000)) }

func isFailedStatus(st string) bool {
	return st == "rejected" || st == "failed" || st == "timed_out"
}

// EvaluateSite ek site ka allocation nikaalta hai aur zarurat ho to profiles bhejta hai.
func (s *Service) EvaluateSite(ctx context.Context, siteID uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Ek site par ek time mein ek hi worker
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1))`,
			"site-power:"+siteID.String()).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return nil
		}

		if _, err := tx.Exec(ctx,
			`INSERT INTO site_power_policies (site_id) VALUES ($1) ON CONFLICT DO NOTHING`, siteID); err != nil {
			return err
		}

		var tenantID uuid.UUID
		var policy string
		var limitKW, nonEVKW, minKW, vehicleKW float64
		if err := tx.QueryRow(ctx, `
			SELECT s.tenant_id, p.policy, s.max_power_kw::float8, p.non_ev_load_kw::float8,
			       p.min_charge_kw::float8, p.vehicle_limit_kw::float8
			FROM sites s JOIN site_power_policies p ON p.site_id = s.id
			WHERE s.id = $1`, siteID).Scan(&tenantID, &policy, &limitKW, &nonEVKW, &minKW, &vehicleKW); err != nil {
			return err
		}

		rows, err := loadSessions(ctx, tx, siteID)
		if err != nil {
			return err
		}

		// PDF: available = site_limit - non_ev_load; requested = min(vehicle_limit, charger_limit)
		limitW := kwToW(limitKW)
		nonEVW := kwToW(nonEVKW)
		availableW := limitW - nonEVW
		if availableW < 0 {
			availableW = 0
		}
		vehicleW := kwToW(vehicleKW)
		minW := kwToW(minKW)

		demands := make([]Demand, len(rows))
		for i, r := range rows {
			demands[i] = Demand{
				ID:         r.id.String(),
				RequestedW: min64(vehicleW, kwToW(r.maxPowerKW)),
				MinW:       minW,
				Priority:   r.priority,
			}
		}

		res, err := Allocate(availableW, demands, Policy(policy))
		if err != nil {
			return fmt.Errorf("allocate: %w", err)
		}
		// Belt and braces: galat allocation kabhi commit nahi hoga
		if err := CheckInvariants(availableW, demands, res); err != nil {
			return err
		}

		changed := false
		sent := 0
		constrained := 0
		sessionIDs := make([]string, 0, len(rows))
		items := make([]events.PowerAllocationItem, 0, len(rows))

		for i, r := range rows {
			a := res.Allocations[i]
			sessionIDs = append(sessionIDs, r.id.String())
			if a.Constrained {
				constrained++
			}
			if r.prevAllocW == nil || *r.prevAllocW != a.AllocatedW ||
				r.prevConstr == nil || *r.prevConstr != a.Constrained {
				changed = true
			}

			// Profile tab bhejte hain jab allocation station ko bataye hue limit se alag ho,
			// ya pichhla profile fail/reject hua aur 30 second ho gaye.
			sentW, cmdID := r.profileSentW, r.profileCmdID
			needSend := sentW == nil || *sentW != a.AllocatedW
			if !needSend && r.cmdStatus != nil && isFailedStatus(*r.cmdStatus) &&
				r.cmdFinished != nil && time.Since(*r.cmdFinished) > retryAfterFailure {
				needSend = true
			}
			if needSend {
				created, err := commands.CreateTx(ctx, tx, commands.CreateParams{
					TenantID:    tenantID,
					StationID:   r.stationID,
					Type:        commands.TypeSetChargingProfile,
					Payload:     profilePayload(r.connectorNo, r.txID, a.AllocatedW),
					RequestedBy: "smart-charging",
					Reason:      "power allocation",
					Timeout:     profileCommandTimeout,
				})
				if err != nil {
					return fmt.Errorf("create profile command: %w", err)
				}
				w := a.AllocatedW
				id := created.ID
				sentW, cmdID = &w, &id
				sent++
			}

			if _, err := tx.Exec(ctx, `
				INSERT INTO power_allocations
				    (session_id, site_id, tenant_id, requested_w, allocated_w, constrained, reason,
				     profile_sent_w, profile_command_id, calculated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
				ON CONFLICT (session_id) DO UPDATE SET
				    requested_w = EXCLUDED.requested_w, allocated_w = EXCLUDED.allocated_w,
				    constrained = EXCLUDED.constrained, reason = EXCLUDED.reason,
				    profile_sent_w = EXCLUDED.profile_sent_w,
				    profile_command_id = EXCLUDED.profile_command_id,
				    calculated_at = EXCLUDED.calculated_at`,
				r.id, siteID, tenantID, a.RequestedW, a.AllocatedW, a.Constrained, a.Reason,
				sentW, cmdID); err != nil {
				return err
			}

			items = append(items, events.PowerAllocationItem{
				SessionID: r.id.String(), TransactionID: r.txID, ConnectorNo: r.connectorNo,
				RequestedW: a.RequestedW, AllocatedW: a.AllocatedW,
				Constrained: a.Constrained, Reason: a.Reason,
			})
		}

		// Jo sessions ab active nahi, unki allocation hatao
		tag, err := tx.Exec(ctx,
			`DELETE FROM power_allocations WHERE site_id = $1 AND session_id::text <> ALL($2)`,
			siteID, sessionIDs)
		if err != nil {
			return err
		}
		removed := tag.RowsAffected()

		// Snapshot har baar update hota hai (calculated_at se pata chalta hai worker zinda hai)
		if _, err := tx.Exec(ctx, `
			INSERT INTO site_power_snapshots
			    (site_id, limit_w, non_ev_load_w, available_w, allocated_w,
			     active_sessions, constrained_sessions, policy, calculated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
			ON CONFLICT (site_id) DO UPDATE SET
			    limit_w = EXCLUDED.limit_w, non_ev_load_w = EXCLUDED.non_ev_load_w,
			    available_w = EXCLUDED.available_w, allocated_w = EXCLUDED.allocated_w,
			    active_sessions = EXCLUDED.active_sessions,
			    constrained_sessions = EXCLUDED.constrained_sessions,
			    policy = EXCLUDED.policy, calculated_at = EXCLUDED.calculated_at`,
			siteID, limitW, nonEVW, availableW, res.AllocatedW, len(rows), constrained, policy); err != nil {
			return err
		}

		// Event sirf tab jab kuch badla (har 5 second spam nahi)
		if changed || removed > 0 {
			if err := outbox.Insert(ctx, tx, outbox.Event{
				Topic:         events.TopicSitePower,
				Key:           siteID.String(),
				TenantID:      tenantID,
				AggregateType: "site",
				AggregateID:   siteID,
				EventType:     events.PowerAllocationCalculated,
				Payload: events.PowerAllocationPayload{
					SiteID: siteID.String(), Policy: policy, LimitW: limitW, NonEVLoadW: nonEVW,
					AvailableW: availableW, AllocatedW: res.AllocatedW, Allocations: items,
				},
			}); err != nil {
				return err
			}
			s.Log.Info("power allocation changed",
				"site", siteID, "policy", policy, "sessions", len(rows), "constrained", constrained,
				"allocated_w", res.AllocatedW, "available_w", availableW, "profiles_sent", sent)
		}
		return nil
	})
}

func loadSessions(ctx context.Context, tx pgx.Tx, siteID uuid.UUID) ([]sessionRow, error) {
	rows, err := tx.Query(ctx, `
		SELECT cs.id, cs.station_id, cs.connector_id, cs.transaction_id, c.connector_no,
		       c.max_power_kw::float8, COALESCE(t.priority, 1),
		       pa.allocated_w, pa.constrained, pa.profile_sent_w, pa.profile_command_id,
		       cmd.status, cmd.finished_at
		FROM charging_sessions cs
		JOIN stations st    ON st.id = cs.station_id
		JOIN connectors c   ON c.id = cs.connector_id
		LEFT JOIN id_tags t ON t.tenant_id = cs.tenant_id AND t.id_tag_hash = cs.id_tag_hash
		LEFT JOIN power_allocations pa ON pa.session_id = cs.id
		LEFT JOIN commands cmd ON cmd.id = pa.profile_command_id
		WHERE st.site_id = $1 AND cs.status IN ('Started', 'Metering')
		ORDER BY cs.started_at, cs.transaction_id`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []sessionRow
	for rows.Next() {
		var r sessionRow
		if err := rows.Scan(&r.id, &r.stationID, &r.connectorID, &r.txID, &r.connectorNo,
			&r.maxPowerKW, &r.priority, &r.prevAllocW, &r.prevConstr, &r.profileSentW,
			&r.profileCmdID, &r.cmdStatus, &r.cmdFinished); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// profilePayload exact OCPP 1.6 SetChargingProfile payload banata hai:
// is transaction ke liye ek TxProfile jo W mein limit deta hai. Limit 0 = charging roko.
func profilePayload(connectorNo, txID int, limitW int64) map[string]any {
	return map[string]any{
		"connectorId": connectorNo,
		"csChargingProfiles": map[string]any{
			"chargingProfileId":      txID,
			"transactionId":          txID,
			"stackLevel":             0,
			"chargingProfilePurpose": "TxProfile",
			"chargingProfileKind":    "Relative",
			"chargingSchedule": map[string]any{
				"chargingRateUnit": "W",
				"chargingSchedulePeriod": []map[string]any{
					{"startPeriod": 0, "limit": float64(limitW)},
				},
			},
		},
	}
}
