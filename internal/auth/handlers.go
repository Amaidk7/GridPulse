package auth

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/Amaidk7/gridpulse/internal/metrics"
)

type Handlers struct {
	Store        *Store
	Limiter      Limiter
	Log          *slog.Logger
	SecureCookie bool // HTTPS par true
	SessionTTL   time.Duration
}

type meResponse struct {
	User struct {
		ID       uuid.UUID `json:"id"`
		TenantID uuid.UUID `json:"tenant_id"`
		Email    string    `json:"email"`
		Role     string    `json:"role"`
	} `json:"user"`
	Permissions []string `json:"permissions"`
}

func newMe(id Identity) meResponse {
	var m meResponse
	m.User.ID, m.User.TenantID, m.User.Email, m.User.Role = id.UserID, id.TenantID, id.Email, string(id.Role)
	m.Permissions = PermissionsFor(id.Role)
	return m
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// NOTE: proxy ke peeche (Vite/nginx) RemoteAddr proxy ka hota hai. Production mein trusted
// proxy header (X-Forwarded-For) alag se configure karna hoga (M9d).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *Handlers) setCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true, // JavaScript cookie padh nahi sakta
		Secure:   h.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

func (h *Handlers) blocked(r *http.Request, ipKey, emailKey string) bool {
	if b, _ := h.Limiter.Blocked(r.Context(), emailKey, EmailLimit); b {
		return true
	}
	b, _ := h.Limiter.Blocked(r.Context(), ipKey, IPLimit)
	return b
}

// POST /api/v1/auth/login
func (h *Handlers) Login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		problem(w, http.StatusBadRequest, "invalid_body", "body must be valid JSON")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		problem(w, http.StatusBadRequest, "invalid_body", "email and password are required")
		return
	}

	ip := clientIP(r)
	ipKey, emailKey := "login:ip:"+ip, "login:email:"+email

	// Pehle rate limit: blocked ho to password check bhi nahi hota
	if h.blocked(r, ipKey, emailKey) {
		metrics.AuthLogins.WithLabelValues("blocked").Inc()
		w.Header().Set("Retry-After", "900")
		problem(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed attempts, try again later")
		return
	}

	user, err := h.Store.FindUserByEmail(ctx, email)
	if err != nil {
		h.Log.Error("user lookup failed", "err", err)
		problem(w, http.StatusInternalServerError, "internal_error", "could not log in")
		return
	}

	ok := false
	if user != nil && user.Status == "active" {
		ok = CheckPassword(user.PasswordHash, req.Password)
	} else {
		DummyCheck(req.Password) // timing se user ka pata na chale
	}
	if !ok {
		_ = h.Limiter.RecordFailure(ctx, emailKey)
		_ = h.Limiter.RecordFailure(ctx, ipKey)
		metrics.AuthLogins.WithLabelValues("failure").Inc()
		h.Log.Warn("login failed", "ip", ip) // email/password log nahi
		if user != nil {
			_ = h.Store.Audit(ctx, user.TenantID, user.ID.String(), "auth.login_failed", "user", user.ID.String(), map[string]any{"ip": ip})
		}
		problem(w, http.StatusUnauthorized, "invalid_credentials", "invalid email or password")
		return
	}

	_ = h.Limiter.Reset(ctx, emailKey)

	token, hash, err := NewToken()
	if err != nil {
		h.Log.Error("token generation failed", "err", err)
		problem(w, http.StatusInternalServerError, "internal_error", "could not log in")
		return
	}
	if err := h.Store.CreateSession(ctx, user.ID, hash, h.SessionTTL, r.UserAgent(), ip); err != nil {
		h.Log.Error("create session failed", "err", err)
		problem(w, http.StatusInternalServerError, "internal_error", "could not log in")
		return
	}
	_ = h.Store.TouchLogin(ctx, user.ID)
	_ = h.Store.Audit(ctx, user.TenantID, user.ID.String(), "auth.login", "user", user.ID.String(), map[string]any{"ip": ip})
	metrics.AuthLogins.WithLabelValues("success").Inc()
	h.setCookie(w, token, int(h.SessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, newMe(Identity{UserID: user.ID, TenantID: user.TenantID, Email: user.Email, Role: user.Role}))
}

// POST /api/v1/auth/logout
func (h *Handlers) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		if id, _ := FromContext(r.Context()); id.UserID != uuid.Nil {
			_ = h.Store.Audit(r.Context(), id.TenantID, id.UserID.String(), "auth.logout", "user", id.UserID.String(), nil)
		}
		_ = h.Store.RevokeSession(r.Context(), HashToken(c.Value))
	}
	h.setCookie(w, "", -1)
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

// GET /api/v1/auth/me
func (h *Handlers) Me(w http.ResponseWriter, r *http.Request) {
	id, _ := FromContext(r.Context())
	writeJSON(w, http.StatusOK, newMe(id))
}