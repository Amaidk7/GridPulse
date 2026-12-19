package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/auth"
	"github.com/Amaidk7/gridpulse/internal/station"
)

func jsonOK(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeStrict(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeProblem(w, http.StatusBadRequest, "invalid_body", "body must be valid JSON with known fields only")
		return false
	}
	return true
}

// auditTx: kisi bhi badlav ke saath usi transaction mein audit row. Secrets kabhi nahi likhte.
func auditTx(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, actor, action, rtype, rid string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
		VALUES ($1, $2, $3, $4, $5, '{}')`, tenant, actor, action, rtype, rid)
	return err
}

// ---------- Users ----------

type UserDTO struct {
	ID          uuid.UUID  `json:"id"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Status      string     `json:"status"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

// GET /api/v1/users   (sirf apne tenant ke users)
func ListUsers(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := db.Query(r.Context(), `
			SELECT id, email, role, status, last_login_at, created_at
			FROM users WHERE tenant_id = $1 ORDER BY email`, scopeTenant(r))
		if err != nil {
			log.Error("list users failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not list users")
			return
		}
		defer rows.Close()
		items := []UserDTO{}
		for rows.Next() {
			var u UserDTO
			if err := rows.Scan(&u.ID, &u.Email, &u.Role, &u.Status, &u.LastLoginAt, &u.CreatedAt); err != nil {
				log.Error("scan user failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not list users")
				return
			}
			items = append(items, u)
		}
		jsonOK(w, http.StatusOK, items)
	}
}

// POST /api/v1/users   body: {email, role, password}. Tenant hamesha login wale ka.
func CreateUser(store *auth.Store, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Email    string `json:"email"`
			Role     string `json:"role"`
			Password string `json:"password"`
		}
		if !decodeStrict(w, r, &req) {
			return
		}
		email := strings.ToLower(strings.TrimSpace(req.Email))
		switch {
		case len(email) < 3 || len(email) > 200 || !strings.Contains(email, "@"):
			writeProblem(w, http.StatusUnprocessableEntity, "invalid_email", "a valid email is required")
			return
		case !auth.ValidRole(req.Role):
			writeProblem(w, http.StatusUnprocessableEntity, "invalid_role",
				"role must be tenant_admin, site_manager, support_engineer or operator")
			return
		}
		hash, err := auth.HashPassword(req.Password, auth.BcryptCost)
		if errors.Is(err, auth.ErrWeakPassword) {
			writeProblem(w, http.StatusUnprocessableEntity, "weak_password", "password must be 10 to 72 characters")
			return
		}
		if err != nil {
			log.Error("hash password failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not create user")
			return
		}

		tenant := scopeTenant(r)
		id, err := store.CreateUser(r.Context(), tenant, email, auth.Role(req.Role), hash)
		if errors.Is(err, auth.ErrEmailTaken) {
			writeProblem(w, http.StatusConflict, "email_taken", "this email is already registered")
			return
		}
		if err != nil {
			log.Error("create user failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not create user")
			return
		}
		_ = store.Audit(r.Context(), tenant, scopeEmail(r), "user.create", "user", id.String(),
			map[string]any{"email": email, "role": req.Role}) // password kabhi nahi
		jsonOK(w, http.StatusCreated, map[string]any{"id": id, "email": email, "role": req.Role})
	}
}

// POST /api/v1/users/{id}/disable  ya  /enable
func SetUserStatus(db *pgxpool.Pool, log *slog.Logger, status string) http.HandlerFunc {
	action := "user.enable"
	if status == "disabled" {
		action = "user.disable"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_id", "user id must be a UUID")
			return
		}
		me, _ := auth.FromContext(ctx)
		if status == "disabled" && id == me.UserID {
			writeProblem(w, http.StatusConflict, "cannot_disable_self", "you cannot disable your own account")
			return
		}

		err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var email string
			// tenant filter: doosre tenant ka user "mila hi nahi"
			if err := tx.QueryRow(ctx, `
				UPDATE users SET status = $2 WHERE id = $1 AND tenant_id = $3 RETURNING email`,
				id, status, scopeTenant(r)).Scan(&email); err != nil {
				return err
			}
			if status == "disabled" {
				if _, err := tx.Exec(ctx, `
					UPDATE user_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
					return err
				}
			}
			return auditTx(ctx, tx, scopeTenant(r), scopeEmail(r), action, "user", id.String())
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "user_not_found", "no such user")
			return
		}
		if err != nil {
			log.Error("set user status failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not update user")
			return
		}
		jsonOK(w, http.StatusOK, map[string]any{"id": id, "status": status})
	}
}

// ---------- Audit log ----------

type AuditDTO struct {
	ID           uuid.UUID       `json:"id"`
	Actor        string          `json:"actor"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	Metadata     json.RawMessage `json:"metadata"`
	CreatedAt    time.Time       `json:"created_at"`
}

// GET /api/v1/audit-logs?limit=100
func ListAuditLogs(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 500 {
				writeProblem(w, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 500")
				return
			}
			limit = n
		}
		rows, err := db.Query(r.Context(), `
			SELECT id, actor_id, action, resource_type, resource_id, metadata, created_at
			FROM audit_logs WHERE tenant_id = $1
			ORDER BY created_at DESC LIMIT $2`, scopeTenant(r), limit)
		if err != nil {
			log.Error("list audit logs failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load audit log")
			return
		}
		defer rows.Close()
		items := []AuditDTO{}
		for rows.Next() {
			var d AuditDTO
			var meta []byte
			if err := rows.Scan(&d.ID, &d.Actor, &d.Action, &d.ResourceType, &d.ResourceID, &meta, &d.CreatedAt); err != nil {
				log.Error("scan audit failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load audit log")
				return
			}
			d.Metadata = json.RawMessage(meta)
			items = append(items, d)
		}
		jsonOK(w, http.StatusOK, items)
	}
}

// ---------- Station credentials ----------

func newStationPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// POST /api/v1/stations/{code}/credentials/rotate
// Naya password SIRF is response mein dikhta hai (DB mein sirf uska hash). Purana turant bekaar,
// aur gateway chalta hua connection bhi 10 second mein kaat deta hai.
func RotateStationCredentials(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		code := r.PathValue("code")
		password, err := newStationPassword()
		if err != nil {
			log.Error("password generation failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not rotate credentials")
			return
		}
		err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var stationID uuid.UUID
			if err := tx.QueryRow(ctx, `
				UPDATE stations
				SET auth_token_hash = $2, credentials_rotated_at = now(),
				    credentials_revoked_at = NULL, kick_requested_at = now()
				WHERE station_code = $1 AND tenant_id = $3
				RETURNING id`, code, station.HashToken(password), scopeTenant(r)).Scan(&stationID); err != nil {
				return err
			}
			return auditTx(ctx, tx, scopeTenant(r), scopeEmail(r), "station.credentials_rotate", "station", stationID.String())
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "station_not_found", "no station with this code")
			return
		}
		if err != nil {
			log.Error("rotate credentials failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not rotate credentials")
			return
		}
		w.Header().Set("Cache-Control", "no-store") // password cache/proxy mein na rahe
		jsonOK(w, http.StatusOK, map[string]string{
			"station_code": code,
			"password":     password,
			"note":         "shown once; store it on the charger now",
		})
	}
}

// POST /api/v1/stations/{code}/credentials/revoke
func RevokeStationCredentials(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		code := r.PathValue("code")
		err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var stationID uuid.UUID
			if err := tx.QueryRow(ctx, `
				UPDATE stations SET credentials_revoked_at = now(), kick_requested_at = now()
				WHERE station_code = $1 AND tenant_id = $2
				RETURNING id`, code, scopeTenant(r)).Scan(&stationID); err != nil {
				return err
			}
			return auditTx(ctx, tx, scopeTenant(r), scopeEmail(r), "station.credentials_revoke", "station", stationID.String())
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "station_not_found", "no station with this code")
			return
		}
		if err != nil {
			log.Error("revoke credentials failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not revoke credentials")
			return
		}
		jsonOK(w, http.StatusOK, map[string]string{"station_code": code, "status": "revoked"})
	}
}
