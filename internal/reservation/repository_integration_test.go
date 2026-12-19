package reservation

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testSetup asli database se connect hota hai. DATABASE_URL na ho to test skip.
// Test CP-DEL-010 ke connector 2 par bahut door future ki windows use karta hai
// (asli data se takrata nahi) aur khatam hone par sab saaf kar deta hai.
func testSetup(t *testing.T) (*Repo, *pgxpool.Pool, uuid.UUID, uuid.UUID) {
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
	var connID, tenantID uuid.UUID
	err = pool.QueryRow(ctx, `
		SELECT c.id, st.tenant_id FROM connectors c
		JOIN stations st ON st.id = c.station_id
		WHERE st.station_code = 'CP-DEL-010' AND c.connector_no = 2`).Scan(&connID, &tenantID)
	if err != nil {
		t.Fatalf("find test connector (is the dev seed loaded?): %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM reservations WHERE requested_by LIKE 'itest-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id LIKE 'itest-%'`)
		pool.Close()
	})
	return NewRepo(pool), pool, connID, tenantID
}

func params(connID, tenantID uuid.UUID, by string, start time.Time, d time.Duration) CreateParams {
	return CreateParams{
		TenantID: tenantID, ConnectorID: connID, IDTag: "TAG-DRIVER-1",
		RequestedBy: by, StartAt: start, EndAt: start.Add(d),
	}
}

// 20 requests EK SAATH, sab ek doosre se overlap karti hain: sirf EK jeetni chahiye.
func TestIntegrationConcurrentOverlapOnlyOneWins(t *testing.T) {
	repo, pool, connID, tenantID := testSetup(t)
	ctx := context.Background()
	base := time.Now().Add(1000 * time.Hour).Truncate(time.Minute)

	const n = 20
	var wg sync.WaitGroup
	release := make(chan struct{})
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-release // sab ek saath chhootein
			_, err := repo.Create(ctx, params(connID, tenantID, "itest-race",
				base.Add(time.Duration(i)*time.Minute), time.Hour))
			results <- err
		}(i)
	}
	close(release)
	wg.Wait()
	close(results)

	ok, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected error (neither success nor conflict): %v", err)
		}
	}
	if ok != 1 || conflicts != n-1 {
		t.Fatalf("expected exactly 1 success and %d conflicts, got %d and %d", n-1, ok, conflicts)
	}

	var rows int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM reservations WHERE requested_by = 'itest-race' AND status = 'active'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("database must hold exactly 1 active reservation, found %d", rows)
	}
}

// 20 requests ek saath, par sab alag time par (overlap nahi): sab jeetni chahiye.
func TestIntegrationConcurrentNonOverlappingAllSucceed(t *testing.T) {
	repo, _, connID, tenantID := testSetup(t)
	ctx := context.Background()
	base := time.Now().Add(1500 * time.Hour).Truncate(time.Minute)

	const n = 20
	var wg sync.WaitGroup
	release := make(chan struct{})
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-release
			_, err := repo.Create(ctx, params(connID, tenantID, "itest-spread",
				base.Add(time.Duration(i)*2*time.Hour), time.Hour))
			results <- err
		}(i)
	}
	close(release)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("non-overlapping reservations must all succeed, got: %v", err)
		}
	}
}

// Back-to-back (10:00-11:00 aur 11:00-12:00) overlap nahi: dono allowed.
func TestIntegrationBackToBackAllowed(t *testing.T) {
	repo, _, connID, tenantID := testSetup(t)
	ctx := context.Background()
	base := time.Now().Add(2000 * time.Hour).Truncate(time.Minute)

	if _, err := repo.Create(ctx, params(connID, tenantID, "itest-b2b", base, time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, params(connID, tenantID, "itest-b2b", base.Add(time.Hour), time.Hour)); err != nil {
		t.Fatalf("back-to-back reservation must be allowed: %v", err)
	}
	if _, err := repo.Create(ctx, params(connID, tenantID, "itest-b2b", base.Add(30*time.Minute), time.Hour)); !errors.Is(err, ErrConflict) {
		t.Fatalf("overlapping reservation must conflict, got %v", err)
	}
}

// Cancel karne se slot khali hota hai; dobara cancel karna mana hai.
func TestIntegrationCancelFreesSlot(t *testing.T) {
	repo, _, connID, tenantID := testSetup(t)
	ctx := context.Background()
	base := time.Now().Add(2500 * time.Hour).Truncate(time.Minute)

	first, err := repo.Create(ctx, params(connID, tenantID, "itest-cancel", base, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, params(connID, tenantID, "itest-cancel", base, time.Hour)); !errors.Is(err, ErrConflict) {
		t.Fatalf("slot is taken, expected conflict, got %v", err)
	}
	if err := repo.Cancel(ctx, first.ID, tenantID, "itest-cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, params(connID, tenantID, "itest-cancel", base, time.Hour)); err != nil {
		t.Fatalf("slot should be free after cancel: %v", err)
	}
	var na *NotActiveError
	if err := repo.Cancel(ctx, first.ID, tenantID, "itest-cancel"); !errors.As(err, &na) || na.Status != "cancelled" {
		t.Fatalf("second cancel must report 'already cancelled', got %v", err)
	}
	if err := repo.Cancel(ctx, uuid.New(), tenantID, "itest-cancel"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id must be ErrNotFound, got %v", err)
	}
}
