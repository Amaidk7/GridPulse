package httpapi

import (
	"encoding/json"
	"net/http"
)

// writeProblem ek jaisa error format deta hai: {"error": "<code>", "detail": "<message>"}.
func writeProblem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "detail": detail})
}
