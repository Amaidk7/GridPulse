package live

import (
	"context"
	"net/http"

	"github.com/Amaidk7/gridpulse/internal/auth"
)

func deny(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":"` + code + `"}`))
}

// Handler: GET /stream. Cookie ke bina 401. Har client ko sirf uske tenant ke events milte hain.
func Handler(h *Hub, store *auth.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(auth.CookieName)
		if err != nil || c.Value == "" {
			deny(w, http.StatusUnauthorized, "unauthenticated")
			return
		}
		hash := auth.HashToken(c.Value)
		id, err := store.LookupSession(r.Context(), hash)
		if err != nil {
			deny(w, http.StatusServiceUnavailable, "auth_unavailable")
			return
		}
		if id == nil {
			deny(w, http.StatusUnauthorized, "unauthenticated")
			return
		}
		h.Serve(w, r, id.TenantID.String(), func(ctx context.Context) bool {
			cur, err := store.LookupSession(ctx, hash)
			return err != nil || cur != nil // DB error par stream chalne do, sirf asli revoke par band
		})
	})
}
