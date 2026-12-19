package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMemoryLimiterBlocksAfterLimitAndExpires(t *testing.T) {
	now := time.Unix(1_000, 0)
	l := NewMemoryLimiter(time.Minute)
	l.Now = func() time.Time { return now }
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		if b, _ := l.Blocked(ctx, "k", 5); b {
			t.Fatalf("must not be blocked after %d failures", i)
		}
		_ = l.RecordFailure(ctx, "k")
	}
	if b, _ := l.Blocked(ctx, "k", 5); !b {
		t.Fatal("must be blocked after 5 failures")
	}
	if b, _ := l.Blocked(ctx, "other", 5); b {
		t.Fatal("other keys are independent")
	}
	now = now.Add(61 * time.Second)
	if b, _ := l.Blocked(ctx, "k", 5); b {
		t.Fatal("block must expire with the window")
	}
	_ = l.RecordFailure(ctx, "k")
	_ = l.Reset(ctx, "k")
	if b, _ := l.Blocked(ctx, "k", 1); b {
		t.Fatal("reset must clear the counter")
	}
}

type brokenLimiter struct{}

func (brokenLimiter) Blocked(context.Context, string, int) (bool, error) {
	return false, errors.New("redis down")
}
func (brokenLimiter) RecordFailure(context.Context, string) error { return errors.New("redis down") }
func (brokenLimiter) Reset(context.Context, string) error         { return errors.New("redis down") }

// Redis band ho tab bhi login rate limit kaam kare, aur error bahar na nikle.
func TestFallbackLimiterWorksWhenPrimaryIsDown(t *testing.T) {
	f := &FallbackLimiter{Primary: brokenLimiter{}, Secondary: NewMemoryLimiter(time.Minute)}
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if err := f.RecordFailure(ctx, "k"); err != nil {
			t.Fatalf("fallback must not surface errors: %v", err)
		}
	}
	blocked, err := f.Blocked(ctx, "k", 5)
	if err != nil || !blocked {
		t.Fatalf("expected blocked via the in-memory fallback, got %v %v", blocked, err)
	}
}

func ok200() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
}

func TestRequire(t *testing.T) {
	cases := []struct {
		name string
		id   *Identity
		perm Permission
		want int
	}{
		{"anonymous gets 401", nil, PermRead, http.StatusUnauthorized},
		{"operator may read", &Identity{Role: RoleOperator}, PermRead, http.StatusOK},
		{"operator may not send commands", &Identity{Role: RoleOperator}, PermCommandSend, http.StatusForbidden},
		{"support may send commands", &Identity{Role: RoleSupportEngineer}, PermCommandSend, http.StatusOK},
		{"support may not edit power policy", &Identity{Role: RoleSupportEngineer}, PermPowerPolicyWrite, http.StatusForbidden},
		{"admin may do everything", &Identity{Role: RoleTenantAdmin}, PermStationCredentials, http.StatusOK},
		{"unknown role is denied", &Identity{Role: Role("x")}, PermRead, http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			if c.id != nil {
				req = req.WithContext(WithIdentity(req.Context(), *c.id))
			}
			rec := httptest.NewRecorder()
			Require(c.perm, ok200()).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("got %d want %d", rec.Code, c.want)
			}
		})
	}
}

func TestCSRFHeaderRequiredOnUnsafeMethods(t *testing.T) {
	h := CSRF(ok200())
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/x", nil))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s without the header must be 403, got %d", m, rec.Code)
		}
		req := httptest.NewRequest(m, "/x", nil)
		req.Header.Set(CSRFHeader, CSRFValue)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s with the header must pass, got %d", m, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET needs no header, got %d", rec.Code)
	}
}
