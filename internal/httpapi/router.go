package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/auth"
	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/reservation"
)

type Deps struct {
	DB           *pgxpool.Pool
	Log          *slog.Logger
	Auth         *auth.Authenticator
	AuthHandlers *auth.Handlers
	Commands     *commands.Repo
	Reservations *reservation.Repo
}

// NewRouter: har route par kaun si permission chahiye, yahin ek nazar mein dikhta hai.
func NewRouter(d Deps) http.Handler {
	mux := instrumentedMux{http.NewServeMux()}

	// ---- public ----
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := d.DB.Ping(r.Context()); err != nil {
			http.Error(w, "database not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready"))
	})
	mux.HandleFunc("POST /api/v1/auth/login", d.AuthHandlers.Login)
	mux.HandleFunc("POST /api/v1/auth/logout", d.AuthHandlers.Logout)
	mux.Handle("GET /api/v1/auth/me", auth.RequireLogin(http.HandlerFunc(d.AuthHandlers.Me)))

	read := func(h http.Handler) http.Handler { return auth.Require(auth.PermRead, h) }

	// ---- read ----
	mux.Handle("GET /api/v1/overview", read(GetOverview(d.DB, d.Log)))
	mux.Handle("GET /api/v1/stations", read(ListStations(d.DB, d.Log)))
	mux.Handle("GET /api/v1/stations/{code}", read(GetStation(d.DB, d.Log)))
	mux.Handle("GET /api/v1/stations/{code}/events", read(StationEvents(d.DB, d.Log)))
	mux.Handle("GET /api/v1/commands/{id}", read(GetCommand(d.DB, d.Log)))
	mux.Handle("GET /api/v1/sessions", read(ListSessions(d.DB, d.Log)))
	mux.Handle("GET /api/v1/sessions/{tx}", read(GetSession(d.DB, d.Log)))
	mux.Handle("GET /api/v1/alerts", read(ListAlerts(d.DB, d.Log)))
	mux.Handle("GET /api/v1/sites", read(ListSites(d.DB, d.Log)))
	mux.Handle("GET /api/v1/sites/{id}/power", read(GetSitePower(d.DB, d.Log)))
	mux.Handle("GET /api/v1/reservations", read(ListReservations(d.DB, d.Log)))
	mux.Handle("GET /api/v1/reservations/{id}", read(GetReservation(d.DB, d.Log)))
	mux.Handle("GET /api/v1/connectors/availability", read(ConnectorAvailability(d.DB, d.Log)))

	// ---- write: har ek ki apni permission ----
	mux.Handle("POST /api/v1/alerts/{id}/acknowledge",
		auth.Require(auth.PermAlertAck, AcknowledgeAlert(d.DB, d.Log)))
	mux.Handle("POST /api/v1/stations/{code}/commands",
		auth.Require(auth.PermCommandSend, CreateCommand(d.DB, d.Commands, d.Log)))
	mux.Handle("PUT /api/v1/sites/{id}/power-policy",
		auth.Require(auth.PermPowerPolicyWrite, PutPowerPolicy(d.DB, d.Log)))
	mux.Handle("POST /api/v1/reservations",
		auth.Require(auth.PermReservationWrite, CreateReservation(d.DB, d.Reservations, d.Log)))
	mux.Handle("DELETE /api/v1/reservations/{id}",
		auth.Require(auth.PermReservationWrite, CancelReservation(d.Reservations, d.Log)))



	// ---- admin: users, audit log, station credentials ----
	mux.Handle("GET /api/v1/users", auth.Require(auth.PermUserManage, ListUsers(d.DB, d.Log)))
	mux.Handle("POST /api/v1/users", auth.Require(auth.PermUserManage, CreateUser(d.Auth.Store, d.Log)))
	mux.Handle("POST /api/v1/users/{id}/disable", auth.Require(auth.PermUserManage, SetUserStatus(d.DB, d.Log, "disabled")))
	mux.Handle("POST /api/v1/users/{id}/enable", auth.Require(auth.PermUserManage, SetUserStatus(d.DB, d.Log, "active")))
	mux.Handle("GET /api/v1/audit-logs", auth.Require(auth.PermAuditRead, ListAuditLogs(d.DB, d.Log)))
	mux.Handle("POST /api/v1/stations/{code}/credentials/rotate",
		auth.Require(auth.PermStationCredentials, RotateStationCredentials(d.DB, d.Log)))
	mux.Handle("POST /api/v1/stations/{code}/credentials/revoke",
		auth.Require(auth.PermStationCredentials, RevokeStationCredentials(d.DB, d.Log)))


	// Order: pehle CSRF, phir session se Identity, phir route (jo permission check karta hai)
	return auth.CSRF(d.Auth.Middleware(mux))
}