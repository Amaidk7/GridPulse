package auth

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

const (
	CookieName = "gp_session"
	CSRFHeader = "X-Requested-With"
	CSRFValue  = "gridpulse"
)

func problem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "detail": detail})
}

// CSRF: badlav wali har request par custom header zaroori. Doosri website bina CORS
// permission ke custom header nahi bhej sakti.
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get(CSRFHeader) != CSRFValue {
			problem(w, http.StatusForbidden, "csrf_check_failed", "missing "+CSRFHeader+" header")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type Authenticator struct {
	Store *Store
	Log   *slog.Logger
}

// Middleware cookie se Identity nikaal ke context mein rakhta hai.
// Ye request ko REJECT nahi karta (public routes bhi isi se guzarte hain); rok Require lagata hai.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
			id, err := a.Store.LookupSession(r.Context(), HashToken(c.Value))
			if err != nil {
				a.Log.Error("session lookup failed", "err", err)
				problem(w, http.StatusServiceUnavailable, "auth_unavailable", "could not verify your session")
				return // fail closed
			}
			if id != nil {
				r = r.WithContext(WithIdentity(r.Context(), *id))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RequireLogin: koi bhi logged-in user.
func RequireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			problem(w, http.StatusUnauthorized, "unauthenticated", "login required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Require: logged-in aur role ke paas ye permission honi chahiye.
func Require(perm Permission, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := FromContext(r.Context())
		if !ok {
			problem(w, http.StatusUnauthorized, "unauthenticated", "login required")
			return
		}
		if !Can(id.Role, perm) {
			problem(w, http.StatusForbidden, "forbidden", "your role is not allowed to do this ("+string(perm)+")")
			return
		}
		next.ServeHTTP(w, r)
	})
}
