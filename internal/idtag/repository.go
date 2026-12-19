package idtag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repo struct{ db *pgxpool.Pool }

func NewRepo(db *pgxpool.Pool) *Repo { return &Repo{db: db} }

func Hash(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return hex.EncodeToString(sum[:])
}

// Status OCPP ka AuthorizationStatus return karta hai:
// Accepted, Blocked, Expired ya Invalid (tag mila hi nahi).
func (r *Repo) Status(ctx context.Context, tenantID uuid.UUID, tag string) (string, error) {
	var status string
	err := r.db.QueryRow(ctx, `
		SELECT CASE WHEN expires_at IS NOT NULL AND expires_at < now()
		            THEN 'Expired' ELSE status END
		FROM id_tags
		WHERE tenant_id = $1 AND id_tag_hash = $2`, tenantID, Hash(tag)).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "Invalid", nil
	}
	return status, err
}
