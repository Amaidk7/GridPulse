package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // timezone data binary mein, Windows par "Asia/Kolkata" ke liye

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/idtag"
	"github.com/Amaidk7/gridpulse/internal/reservation"
)

// Storage UTC mein, display site ke timezone mein.
func localize(t time.Time, tz string) string {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return t.UTC().Format(time.RFC3339)
	}
	return t.In(loc).Format(time.RFC3339)
}

type ReservationDTO struct {
	ID           uuid.UUID  `json:"id"`
	StationCode  string     `json:"station_code"`
	ConnectorNo  int        `json:"connector_no"`
	Status       string     `json:"status"`
	StatusReason string     `json:"status_reason"`
	RequestedBy  string     `json:"requested_by"`
	StartAt      time.Time  `json:"start_at"` // UTC
	EndAt        time.Time  `json:"end_at"`   // UTC
	StartLocal   string     `json:"start_local"`
	EndLocal     string     `json:"end_local"`
	Timezone     string     `json:"timezone"`
	CreatedAt    time.Time  `json:"created_at"`
	SessionID    *uuid.UUID `json:"session_id"`
}

const reservationSelect = `
	SELECT r.id, st.station_code, c.connector_no, r.status, r.status_reason, r.requested_by,
	       r.start_at, r.end_at, r.created_at, r.session_id, s.timezone
	FROM reservations r
	JOIN connectors c ON c.id = r.connector_id
	JOIN stations st  ON st.id = c.station_id
	JOIN sites s      ON s.id = st.site_id`

func scanReservation(row pgx.Row) (ReservationDTO, error) {
	var d ReservationDTO
	if err := row.Scan(&d.ID, &d.StationCode, &d.ConnectorNo, &d.Status, &d.StatusReason,
		&d.RequestedBy, &d.StartAt, &d.EndAt, &d.CreatedAt, &d.SessionID, &d.Timezone); err != nil {
		return d, err
	}
	d.StartAt, d.EndAt = d.StartAt.UTC(), d.EndAt.UTC()
	d.StartLocal, d.EndLocal = localize(d.StartAt, d.Timezone), localize(d.EndAt, d.Timezone)
	return d, nil
}

// lookupConnector station code + connector number se connector ID, tenant aur site timezone nikalta hai.
func lookupConnector(r *http.Request, db *pgxpool.Pool, code string, no int) (connID, tenantID uuid.UUID, tz string, err error) {
	err = db.QueryRow(r.Context(), `
		SELECT c.id, st.tenant_id, s.timezone
		FROM connectors c
		JOIN stations st ON st.id = c.station_id
		JOIN sites s     ON s.id = st.site_id
		WHERE st.station_code = $1 AND c.connector_no = $2 AND st.tenant_id = $3 AND st.tenant_id = $3 AND st.tenant_id = $3
		ORDER BY st.created_at LIMIT 1`, code, no, scopeTenant(r)).Scan(&connID, &tenantID, &tz)
	return
}

// ---------- POST /api/v1/reservations ----------

type createReservationRequest struct {
	StationCode string `json:"station_code"`
	ConnectorNo int    `json:"connector_no"`
	IDTag       string `json:"id_tag"`
	StartAt     string `json:"start_at"`
	EndAt       string `json:"end_at"`
	RequestedBy string `json:"requested_by"`
}

func CreateReservation(db *pgxpool.Pool, repo *reservation.Repo, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		var req createReservationRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_body", "body must be valid JSON with known fields only")
			return
		}
		by := strings.TrimSpace(scopeEmail(r))
		if by == "" {
			by = "operator"
		}
		switch {
		case len(by) > 100:
			writeProblem(w, http.StatusUnprocessableEntity, "field_too_long", "requested_by max 100 characters")
			return
		case req.StationCode == "" || req.ConnectorNo < 1:
			writeProblem(w, http.StatusUnprocessableEntity, "invalid_connector", "station_code and connector_no (>= 1) are required")
			return
		case req.IDTag == "" || len(req.IDTag) > 20:
			writeProblem(w, http.StatusUnprocessableEntity, "invalid_id_tag", "id_tag must be 1-20 characters")
			return
		}

		start, err1 := time.Parse(time.RFC3339, req.StartAt)
		end, err2 := time.Parse(time.RFC3339, req.EndAt)
		if err1 != nil || err2 != nil {
			writeProblem(w, http.StatusUnprocessableEntity, "invalid_time",
				"start_at and end_at must be RFC3339 with a timezone, e.g. 2026-12-06T10:00:00Z")
			return
		}
		if v := reservation.ValidateWindow(time.Now(), start, end); v != nil {
			writeProblem(w, http.StatusUnprocessableEntity, v.Code, v.Detail)
			return
		}

		connID, tenantID, tz, err := lookupConnector(r, db, req.StationCode, req.ConnectorNo)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "connector_not_found", "no such station/connector")
			return
		}
		if err != nil {
			log.Error("connector lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not create reservation")
			return
		}

		// Tag authorized hona chahiye warna reservation bekaar hai
		var tagStatus string
		err = db.QueryRow(ctx, `SELECT status FROM id_tags WHERE tenant_id = $1 AND id_tag_hash = $2`,
			tenantID, idtag.Hash(req.IDTag)).Scan(&tagStatus)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && tagStatus != "Accepted") {
			writeProblem(w, http.StatusUnprocessableEntity, "tag_not_authorized", "this id_tag is not authorized to charge")
			return
		}
		if err != nil {
			log.Error("tag lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not create reservation")
			return
		}

		created, err := repo.Create(ctx, reservation.CreateParams{
			TenantID: tenantID, ConnectorID: connID, IDTag: req.IDTag,
			RequestedBy: by, StartAt: start, EndAt: end,
		})
		switch {
		case errors.Is(err, reservation.ErrConflict):
			body := map[string]any{
				"error":  "reservation_conflict",
				"detail": "this connector is already reserved for an overlapping time",
			}
			if c, ferr := repo.FindConflict(ctx, connID, start, end); ferr == nil && c != nil {
				body["conflicts_with"] = map[string]any{
					"start_at": c.Start.UTC(), "end_at": c.End.UTC(),
					"start_local": localize(c.Start, tz), "end_local": localize(c.End, tz),
				}
			}
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(body)
			return
		case err != nil:
			log.Error("create reservation failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not create reservation")
			return
		}

		dto, err := scanReservation(db.QueryRow(ctx, reservationSelect+` WHERE r.id = $1`, created.ID))
		if err != nil {
			log.Error("reload reservation failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "reservation created but could not be loaded")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "/api/v1/reservations/"+created.ID.String())
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(dto)
	}
}

// ---------- GET /api/v1/reservations ----------

// Filters: station_code, connector_no, status=active|fulfilled|cancelled|expired|all (default active), limit
func ListReservations(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		status := q.Get("status")
		if status == "" {
			status = "active"
		}
		switch status {
		case "active", "fulfilled", "cancelled", "expired", "all":
		default:
			writeProblem(w, http.StatusBadRequest, "invalid_status", "status must be active, fulfilled, cancelled, expired or all")
			return
		}
		connectorNo := 0
		if v := q.Get("connector_no"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				writeProblem(w, http.StatusBadRequest, "invalid_connector_no", "connector_no must be a number >= 1")
				return
			}
			connectorNo = n
		}
		limit := 100
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 500 {
				writeProblem(w, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 500")
				return
			}
			limit = n
		}

		rows, err := db.Query(r.Context(), reservationSelect+`
			WHERE ($1::text = '' OR st.station_code = $1)
			  AND ($2::int = 0 OR c.connector_no = $2)
			  AND ($3::text = 'all' OR r.status = $3) AND r.tenant_id = $5 AND r.tenant_id = $5 AND r.tenant_id = $5
			ORDER BY r.start_at
			LIMIT $4`, q.Get("station_code"), connectorNo, status, limit, scopeTenant(r))
		if err != nil {
			log.Error("list reservations failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not list reservations")
			return
		}
		defer rows.Close()

		items := []ReservationDTO{}
		for rows.Next() {
			d, err := scanReservation(rows)
			if err != nil {
				log.Error("scan reservation failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not list reservations")
				return
			}
			items = append(items, d)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}
}

// ---------- GET /api/v1/reservations/{id} ----------

func GetReservation(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_id", "reservation id must be a UUID")
			return
		}
		d, err := scanReservation(db.QueryRow(r.Context(), reservationSelect+` WHERE r.id = $1 AND r.tenant_id = $2`, id, scopeTenant(r)))
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "reservation_not_found", "no such reservation")
			return
		}
		if err != nil {
			log.Error("get reservation failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load reservation")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(d)
	}
}

// ---------- DELETE /api/v1/reservations/{id}?by=name ----------

func CancelReservation(repo *reservation.Repo, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_id", "reservation id must be a UUID")
			return
		}
		by := strings.TrimSpace(scopeEmail(r))
		if by == "" {
			by = "operator"
		}
		if len(by) > 100 {
			writeProblem(w, http.StatusUnprocessableEntity, "field_too_long", "by max 100 characters")
			return
		}

		err = repo.Cancel(r.Context(), id, scopeTenant(r), by)
		var notActive *reservation.NotActiveError
		switch {
		case errors.Is(err, reservation.ErrNotFound):
			writeProblem(w, http.StatusNotFound, "reservation_not_found", "no such reservation")
			return
		case errors.As(err, &notActive):
			writeProblem(w, http.StatusConflict, "reservation_not_active", "reservation is already "+notActive.Status)
			return
		case errors.Is(err, reservation.ErrCancelWindowClosed):
			writeProblem(w, http.StatusConflict, "cancellation_window_closed",
				"a reservation can only be cancelled before its start time")
			return
		case err != nil:
			log.Error("cancel reservation failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not cancel reservation")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "cancelled"})
	}
}

// ---------- GET /api/v1/connectors/availability ----------

type windowDTO struct {
	StartAt    time.Time `json:"start_at"`
	EndAt      time.Time `json:"end_at"`
	StartLocal string    `json:"start_local"`
	EndLocal   string    `json:"end_local"`
	Status     string    `json:"status,omitempty"`
}

// ?station_code=CP-DEL-001&connector_no=1&from=...&to=...  (default: abhi se agle 24 ghante, max 14 din)
func ConnectorAvailability(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		no, err := strconv.Atoi(q.Get("connector_no"))
		if q.Get("station_code") == "" || err != nil || no < 1 {
			writeProblem(w, http.StatusBadRequest, "invalid_connector", "station_code and connector_no (>= 1) are required")
			return
		}

		from := time.Now().UTC()
		if v := q.Get("from"); v != "" {
			if from, err = time.Parse(time.RFC3339, v); err != nil {
				writeProblem(w, http.StatusBadRequest, "invalid_time", "from must be RFC3339 with a timezone")
				return
			}
		}
		to := from.Add(24 * time.Hour)
		if v := q.Get("to"); v != "" {
			if to, err = time.Parse(time.RFC3339, v); err != nil {
				writeProblem(w, http.StatusBadRequest, "invalid_time", "to must be RFC3339 with a timezone")
				return
			}
		}
		if !to.After(from) || to.Sub(from) > 14*24*time.Hour {
			writeProblem(w, http.StatusBadRequest, "invalid_range", "to must be after from, and the range at most 14 days")
			return
		}

		connID, _, tz, err := lookupConnector(r, db, q.Get("station_code"), no)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "connector_not_found", "no such station/connector")
			return
		}
		if err != nil {
			log.Error("connector lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load availability")
			return
		}

		rows, err := db.Query(r.Context(), `
			SELECT start_at, end_at, status FROM reservations
			WHERE connector_id = $1 AND status IN ('active', 'fulfilled')
			  AND tstzrange(start_at, end_at, '[)') && tstzrange($2, $3, '[)')
			ORDER BY start_at`, connID, from, to)
		if err != nil {
			log.Error("availability query failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load availability")
			return
		}
		defer rows.Close()

		busy := []windowDTO{}
		var windows []reservation.Window
		for rows.Next() {
			var s, e time.Time
			var status string
			if err := rows.Scan(&s, &e, &status); err != nil {
				log.Error("scan failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load availability")
				return
			}
			s, e = s.UTC(), e.UTC()
			windows = append(windows, reservation.Window{Start: s, End: e})
			busy = append(busy, windowDTO{StartAt: s, EndAt: e, StartLocal: localize(s, tz), EndLocal: localize(e, tz), Status: status})
		}

		free := []windowDTO{}
		for _, f := range reservation.FreeWindows(from.UTC(), to.UTC(), windows) {
			free = append(free, windowDTO{StartAt: f.Start, EndAt: f.End,
				StartLocal: localize(f.Start, tz), EndLocal: localize(f.End, tz)})
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"station_code": q.Get("station_code"), "connector_no": no, "timezone": tz,
			"from": from.UTC(), "to": to.UTC(), "busy": busy, "free": free,
		})
	}
}
