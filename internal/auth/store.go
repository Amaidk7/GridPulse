package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	SessionTTL  = 12 * time.Hour // absolute limit
	IdleTimeout = 2 * time.Hour  // itni der koi request na aaye to session khatam
)

var (
	ErrEmailTaken   = errors.New("email already registered")
	ErrUserNotFound = errors.New("user not found")
)

type User struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	Email        string
	PasswordHash string
	Role         Role
	Status       string
}

type Store struct{ DB *pgxpool.Pool }

// FindUserByEmail: nahi mila to (nil, nil).
func (s *Store) FindUserByEmail(ctx context.Context, email string) (*User, error) {
	var u User
	var role string
	err := s.DB.QueryRow(ctx, `
		SELECT id, tenant_id, email, password_hash, role, status
		FROM users WHERE lower(email) = lower($1)`, email).
		Scan(&u.ID, &u.TenantID, &u.Email, &u.PasswordHash, &role, &u.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = Role(role)
	return &u, nil
}

func (s *Store) CreateUser(ctx context.Context, tenantID uuid.UUID, email string, role Role, passwordHash string) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.DB.QueryRow(ctx, `
		INSERT INTO users (tenant_id, email, role, password_hash)
		VALUES ($1, $2, $3, $4) RETURNING id`, tenantID, email, string(role), passwordHash).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return uuid.Nil, ErrEmailTaken
	}
	return id, err
}

// SetPassword password badalta hai aur us user ke saare purane sessions revoke kar deta hai.
func (s *Store) SetPassword(ctx context.Context, email, passwordHash string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE users SET password_hash = $2 WHERE lower(email) = lower($1) RETURNING id`,
			email, passwordHash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE user_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, id)
		return err
	})
}

func (s *Store) CreateSession(ctx context.Context, userID uuid.UUID, tokenHash string, ttl time.Duration, userAgent, ip string) error {
	_, err := s.DB.Exec(ctx, `
		INSERT INTO user_sessions (token_hash, user_id, expires_at, user_agent, ip)
		VALUES ($1, $2, now() + make_interval(secs => $3), left($4, 300), $5)`,
		tokenHash, userID, ttl.Seconds(), userAgent, ip)
	return err
}

// LookupSession: valid session ho to Identity, warna (nil, nil).
// Valid = revoke nahi hua, expire nahi hua, idle timeout nahi hua, aur user abhi active hai.
func (s *Store) LookupSession(ctx context.Context, tokenHash string) (*Identity, error) {
	var id Identity
	var role string
	var lastSeen time.Time
	err := s.DB.QueryRow(ctx, `
		SELECT u.id, u.tenant_id, u.email, u.role, s.last_seen_at
		FROM user_sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND s.last_seen_at > now() - make_interval(secs => $2)
		  AND u.status = 'active'`, tokenHash, IdleTimeout.Seconds()).
		Scan(&id.UserID, &id.TenantID, &id.Email, &role, &lastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	id.Role = Role(role)
	if time.Since(lastSeen) > time.Minute { // har request par write nahi, minute mein ek baar
		_, _ = s.DB.Exec(ctx, `UPDATE user_sessions SET last_seen_at = now() WHERE token_hash = $1`, tokenHash)
	}
	return &id, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash string) error {
	_, err := s.DB.Exec(ctx, `
		UPDATE user_sessions SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`, tokenHash)
	return err
}

func (s *Store) TouchLogin(ctx context.Context, userID uuid.UUID) error {
	_, err := s.DB.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, userID)
	return err
}

// Audit: password ya token kabhi metadata mein nahi jata.
func (s *Store) Audit(ctx context.Context, tenantID uuid.UUID, actor, action, resourceType, resourceID string, meta map[string]any) error {
	if meta == nil {
		meta = map[string]any{}
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `
		INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6)`, tenantID, actor, action, resourceType, resourceID, body)
	return err
}
