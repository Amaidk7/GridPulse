package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Amaidk7/gridpulse/migrations"
)

const advisoryLockKey = 727274 // do migrate ek saath na chalein

func isSeed(name string) bool {
	return strings.HasPrefix(name, "998_") || strings.HasPrefix(name, "999_")
}

func main() {
	baseline := flag.Bool("baseline", false, "mark files as applied WITHOUT running them (for a database that was set up by hand)")
	seed := flag.Bool("seed", os.Getenv("MIGRATE_SEED") == "true", "also apply the dev seed files (998_*, 999_*). Never in production")
	timeout := flag.Duration("timeout", 2*time.Minute, "overall time limit")
	flag.Parse()

	if err := run(*baseline, *seed, *timeout); err != nil {
		fmt.Fprintln(os.Stderr, "migrate failed:", err)
		os.Exit(1)
	}
}

func listFiles(seed bool) ([]string, error) {
	all, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range all {
		if isSeed(f) && !seed {
			continue
		}
		out = append(out, f)
	}
	sort.Strings(out)
	return out, nil
}

func run(baseline, seed bool, timeout time.Duration) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Database abhi uth rahi ho to thoda ruk ke dobara koshish karo
	var conn *pgx.Conn
	var err error
	for attempt := 1; attempt <= 15; attempt++ {
		if conn, err = pgx.Connect(ctx, url); err == nil {
			break
		}
		fmt.Printf("database not ready (attempt %d): %v\n", attempt, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())

	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(advisoryLockKey)); err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
		    filename   TEXT PRIMARY KEY,
		    applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}

	applied := map[string]bool{}
	rows, err := conn.Query(ctx, `SELECT filename FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			rows.Close()
			return err
		}
		applied[f] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	files, err := listFiles(seed)
	if err != nil {
		return err
	}

	// Haath se banai hui database par galti se migrations dobara chalne se roko
	if len(applied) == 0 && !baseline {
		var hasTables bool
		if err := conn.QueryRow(ctx, `SELECT to_regclass('public.tenants') IS NOT NULL`).Scan(&hasTables); err != nil {
			return err
		}
		if hasTables {
			return fmt.Errorf("this database already has tables but no migration history. " +
				"If it was set up by hand, run once with -baseline (add -seed if the dev seed files were applied too)")
		}
	}

	for _, name := range files {
		if applied[name] {
			continue
		}
		if baseline {
			if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (filename) VALUES ($1)`, name); err != nil {
				return err
			}
			fmt.Println("baselined", name)
			continue
		}
		sqlText, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
			_ = tx.Rollback(context.Background())
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (filename) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(context.Background())
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		fmt.Println("applied", name)
	}
	fmt.Println("migrations up to date")
	return nil
}
