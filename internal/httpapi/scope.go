package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Amaidk7/gridpulse/internal/auth"
)

// scopeTenant: login hue user ka tenant. Identity na ho to uuid.Nil milta hai aur koi row
// match nahi hoti (fail closed). Tenant KABHI request ke URL/body se nahi liya jata.
func scopeTenant(r *http.Request) uuid.UUID {
	id, _ := auth.FromContext(r.Context())
	return id.TenantID
}

// scopeEmail: actor ka naam identity se aata hai, body se nahi, to koi doosre ke naam se kaam nahi kar sakta.
func scopeEmail(r *http.Request) string {
	id, ok := auth.FromContext(r.Context())
	if !ok {
		return "unknown"
	}
	return id.Email
}
