package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/Amaidk7/gridpulse/internal/auth"
	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/reservation"
)

const (
	tenantA  = "11111111-1111-1111-1111-111111111111"
	tenantB  = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	siteB    = "bbbbbbbb-0000-0000-0000-000000000001"
	stationB = "bbbbbbbb-0000-0000-0000-0000000000a1"
	sessB    = "bbbbbbbb-0000-0000-0000-0000000000d1"
	alertB   = "bbbbbbbb-0000-0000-0000-0000000000e1"
	cmdB     = "bbbbbbbb-0000-0000-0000-0000000000f1"
	resB     = "bbbbbbbb-0000-0000-0000-000000000051"
)

// Tenant B ke data mein ye markers hain: tenant A ke kisi jawab mein inmein se kuch nahi aana chahiye.
var leakMarkers = []string{"CP-B-001", "B Vendor", "B Site", "tenant B secret", "TAG-B-1", "itest-b-admin"}

type env struct {
	srv                *httptest.Server
	pool               *pgxpool.Pool
	tokA, tokB, tokOpA string
}

func setup(t *testing.T) *env {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set; skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, tenantB).Scan(&n); err != nil || n != 1 {
		t.Fatal("tenant B seed is missing: run migrations/998_dev_tenant_b.sql first")
	}

	store := &auth.Store{DB: pool}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(NewRouter(Deps{
		DB:           pool,
		Log:          log,
		Auth:         &auth.Authenticator{Store: store, Log: log},
		AuthHandlers: &auth.Handlers{Store: store, Limiter: auth.NewMemoryLimiter(time.Minute), Log: log, SessionTTL: time.Hour},
		Commands:     commands.NewRepo(pool),
		Reservations: reservation.NewRepo(pool),
	}))

	mk := func(tenant, email string, role auth.Role) string {
		hash, err := auth.HashPassword("isolation-test-pw", bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		uid, err := store.CreateUser(ctx, uuid.MustParse(tenant), email, role, hash)
		if errors.Is(err, auth.ErrEmailTaken) {
			u, ferr := store.FindUserByEmail(ctx, email)
			if ferr != nil || u == nil {
				t.Fatalf("find existing user: %v", ferr)
			}
			uid = u.ID
		} else if err != nil {
			t.Fatal(err)
		}
		token, tokenHash, err := auth.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := store.CreateSession(ctx, uid, tokenHash, time.Hour, "itest", "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
		return token
	}

	e := &env{
		srv:    srv,
		pool:   pool,
		tokA:   mk(tenantA, "itest-a-admin@isolation.test", auth.RoleTenantAdmin),
		tokB:   mk(tenantB, "itest-b-admin@isolation.test", auth.RoleTenantAdmin),
		tokOpA: mk(tenantA, "itest-a-operator@isolation.test", auth.RoleOperator),
	}
	t.Cleanup(func() {
		srv.Close()
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE email LIKE 'itest-%@isolation.test'`) // sessions cascade
		_, _ = pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id LIKE 'itest-%'`)
		pool.Close()
	})
	return e
}

func (e *env) call(t *testing.T, token, method, path string, body any) (int, string) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.CSRFHeader, auth.CSRFValue)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (e *env) scalarInt(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return n
}

func (e *env) scalarString(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return s
}

func noLeak(t *testing.T, what, body string) {
	t.Helper()
	for _, m := range leakMarkers {
		if strings.Contains(body, m) {
			cut := body
			if len(cut) > 300 {
				cut = cut[:300] + "..."
			}
			t.Fatalf("%s leaked tenant B data (%q): %s", what, m, cut)
		}
	}
}

// Tenant A ka admin, Tenant B ki har cheez par hamla kare: har jawab 404 hona chahiye,
// kuch leak nahi hona chahiye, aur Tenant B ka database mein kuch badalna nahi chahiye.
func TestIsolationTenantACannotReachTenantB(t *testing.T) {
	e := setup(t)
	txB := e.scalarInt(t, `SELECT transaction_id FROM charging_sessions WHERE id = $1`, sessB)
	userB := e.scalarString(t, `SELECT id::text FROM users WHERE email = 'itest-b-admin@isolation.test'`)
	soon := time.Now().UTC().Add(5 * time.Hour)

	type probe struct {
		name, method, path string
		body               any
	}
	probes := []probe{
		{"station detail", "GET", "/api/v1/stations/CP-B-001", nil},
		{"station timeline", "GET", "/api/v1/stations/CP-B-001/events", nil},
		{"session detail", "GET", "/api/v1/sessions/" + itoa(txB), nil},
		{"command status", "GET", "/api/v1/commands/" + cmdB, nil},
		{"acknowledge alert", "POST", "/api/v1/alerts/" + alertB + "/acknowledge", map[string]any{}},
		{"site power", "GET", "/api/v1/sites/" + siteB + "/power", nil},
		{"change power policy", "PUT", "/api/v1/sites/" + siteB + "/power-policy", map[string]any{"site_limit_kw": 1}},
		{"reservation detail", "GET", "/api/v1/reservations/" + resB, nil},
		{"cancel reservation", "DELETE", "/api/v1/reservations/" + resB, nil},
		{"send remote command", "POST", "/api/v1/stations/CP-B-001/commands",
			map[string]any{"type": "RemoteStopTransaction", "transaction_id": txB}},
		{"create reservation", "POST", "/api/v1/reservations", map[string]any{
			"station_code": "CP-B-001", "connector_no": 2, "id_tag": "TAG-DRIVER-1",
			"start_at": soon.Format(time.RFC3339), "end_at": soon.Add(time.Hour).Format(time.RFC3339)}},
		{"availability", "GET", "/api/v1/connectors/availability?station_code=CP-B-001&connector_no=1", nil},
		{"rotate credentials", "POST", "/api/v1/stations/CP-B-001/credentials/rotate", map[string]any{}},
		{"revoke credentials", "POST", "/api/v1/stations/CP-B-001/credentials/revoke", map[string]any{}},
		{"disable user", "POST", "/api/v1/users/" + userB + "/disable", map[string]any{}},
	}
	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			code, body := e.call(t, e.tokA, p.method, p.path, p.body)
			if code != http.StatusNotFound {
				t.Fatalf("%s %s as tenant A: want 404, got %d: %s", p.method, p.path, code, body)
			}
			noLeak(t, p.name, body)
		})
	}

	// Hamlon ke baad Tenant B ka data bilkul waisa hi hona chahiye
	if n := e.scalarInt(t, `SELECT count(*) FROM fault_alerts WHERE id = $1 AND acknowledged_at IS NULL AND resolved_at IS NULL`, alertB); n != 1 {
		t.Fatal("tenant B's alert was modified by tenant A")
	}
	if n := e.scalarInt(t, `SELECT max_power_kw::int FROM sites WHERE id = $1`, siteB); n != 100 {
		t.Fatalf("tenant B's site limit was changed to %d", n)
	}
	if n := e.scalarInt(t, `SELECT count(*) FROM reservations WHERE id = $1 AND status = 'active'`, resB); n != 1 {
		t.Fatal("tenant B's reservation was cancelled by tenant A")
	}
	if n := e.scalarInt(t, `SELECT count(*) FROM users WHERE id::text = $1 AND status = 'active'`, userB); n != 1 {
		t.Fatal("tenant B's user was disabled by tenant A")
	}
	if n := e.scalarInt(t, `SELECT count(*) FROM stations WHERE id = $1 AND credentials_rotated_at IS NULL AND credentials_revoked_at IS NULL`, stationB); n != 1 {
		t.Fatal("tenant B's station credentials were touched by tenant A")
	}
	if n := e.scalarInt(t, `SELECT count(*) FROM commands WHERE tenant_id = $1 AND requested_by LIKE 'itest-%'`, tenantB); n != 0 {
		t.Fatal("tenant A created a command in tenant B")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// Har list endpoint sirf apne tenant ka data de.
func TestIsolationListsContainOnlyOwnTenant(t *testing.T) {
	e := setup(t)
	for _, path := range []string{
		"/api/v1/stations", "/api/v1/sessions", "/api/v1/alerts?state=all", "/api/v1/sites",
		"/api/v1/reservations?status=all", "/api/v1/users", "/api/v1/audit-logs", "/api/v1/overview",
	} {
		code, body := e.call(t, e.tokA, "GET", path, nil)
		if code != http.StatusOK {
			t.Fatalf("GET %s as tenant A: want 200, got %d: %s", path, code, body)
		}
		noLeak(t, path, body)
	}

	// Station ginti: A ko apni hi dikhni chahiye
	wantA := e.scalarInt(t, `SELECT count(*) FROM stations WHERE tenant_id = $1`, tenantA)
	_, body := e.call(t, e.tokA, "GET", "/api/v1/stations", nil)
	var list []map[string]any
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != wantA {
		t.Fatalf("tenant A should see %d stations, got %d", wantA, len(list))
	}

	_, ov := e.call(t, e.tokA, "GET", "/api/v1/overview", nil)
	var o struct {
		Stations struct {
			Total int `json:"total"`
		} `json:"stations"`
	}
	if err := json.Unmarshal([]byte(ov), &o); err != nil {
		t.Fatal(err)
	}
	if o.Stations.Total != wantA {
		t.Fatalf("overview for tenant A counts %d stations, expected %d", o.Stations.Total, wantA)
	}

	// Tenant B ko apna data dikhna chahiye (aur A ka nahi)
	_, bList := e.call(t, e.tokB, "GET", "/api/v1/stations", nil)
	if !strings.Contains(bList, "CP-B-001") || strings.Contains(bList, "CP-DEL-002") {
		t.Fatalf("tenant B must see its own stations only, got: %s", bList)
	}
}

// Ek hi station code (CP-DEL-001) do tenants mein: har ko apna hi station mile.
func TestIsolationSameStationCodeInTwoTenants(t *testing.T) {
	e := setup(t)
	codeA, a := e.call(t, e.tokA, "GET", "/api/v1/stations/CP-DEL-001", nil)
	codeB, b := e.call(t, e.tokB, "GET", "/api/v1/stations/CP-DEL-001", nil)
	if codeA != 200 || codeB != 200 {
		t.Fatalf("both tenants own a CP-DEL-001, got %d and %d", codeA, codeB)
	}
	if !strings.Contains(a, "Delhi Demo Site") || strings.Contains(a, "B Site") || strings.Contains(a, "B Vendor") {
		t.Fatalf("tenant A got the wrong CP-DEL-001: %s", a)
	}
	if !strings.Contains(b, "B Site") || strings.Contains(b, "Delhi Demo Site") {
		t.Fatalf("tenant B got the wrong CP-DEL-001: %s", b)
	}
}

// Roles server par enforce hote hain (sirf RBAC, tenant ka sawal nahi).
func TestRBACOnAdminEndpoints(t *testing.T) {
	e := setup(t)
	cases := []struct {
		name, token, method, path string
		body                      any
		want                      int
	}{
		{"anonymous cannot list stations", "", "GET", "/api/v1/stations", nil, 401},
		{"anonymous cannot open audit log", "", "GET", "/api/v1/audit-logs", nil, 401},
		{"operator cannot list users", e.tokOpA, "GET", "/api/v1/users", nil, 403},
		{"operator cannot read audit log", e.tokOpA, "GET", "/api/v1/audit-logs", nil, 403},
		{"operator cannot rotate credentials", e.tokOpA, "POST", "/api/v1/stations/CP-DEL-001/credentials/rotate", map[string]any{}, 403},
		{"operator cannot send commands", e.tokOpA, "POST", "/api/v1/stations/CP-DEL-001/commands", map[string]any{"type": "RemoteStopTransaction", "transaction_id": 1}, 403},
		{"admin can list users", e.tokA, "GET", "/api/v1/users", nil, 200},
		{"admin can read audit log", e.tokA, "GET", "/api/v1/audit-logs", nil, 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, body := e.call(t, c.token, c.method, c.path, c.body)
			if code != c.want {
				t.Fatalf("want %d, got %d: %s", c.want, code, body)
			}
		})
	}
}
