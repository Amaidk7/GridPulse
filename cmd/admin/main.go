package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/auth"
	"github.com/Amaidk7/gridpulse/internal/config"
	"github.com/Amaidk7/gridpulse/internal/database"
)

const demoTenant = "11111111-1111-1111-1111-111111111111"

func usage() {
	fmt.Println(`usage:
  go run ./cmd/admin create-user  -email a@b.com -role operator [-tenant <uuid>] [-password ...]
  go run ./cmd/admin set-password -email a@b.com [-password ...]
  go run ./cmd/admin list-users
password: -password flag ya GP_PASSWORD environment variable (kam se kam 10 characters).
Flag shell history mein reh jata hai, isliye asli deployment mein GP_PASSWORD use karo.`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer pool.Close()
	store := &auth.Store{DB: pool}

	switch os.Args[1] {
	case "create-user":
		createUser(ctx, store, os.Args[2:])
	case "set-password":
		setPassword(ctx, store, os.Args[2:])
	case "list-users":
		listUsers(ctx, pool)
	default:
		usage()
		os.Exit(2)
	}
}

func createUser(ctx context.Context, store *auth.Store, args []string) {
	fs := flag.NewFlagSet("create-user", flag.ExitOnError)
	tenant := fs.String("tenant", demoTenant, "tenant id")
	email := fs.String("email", "", "email")
	role := fs.String("role", "operator", "tenant_admin | site_manager | support_engineer | operator")
	password := fs.String("password", os.Getenv("GP_PASSWORD"), "password")
	_ = fs.Parse(args)

	tid, err := uuid.Parse(*tenant)
	if err != nil || *email == "" || !auth.ValidRole(*role) {
		log.Fatal("need a valid -tenant, -email and -role")
	}
	hash, err := auth.HashPassword(*password, auth.BcryptCost)
	if err != nil {
		log.Fatalf("password: %v", err)
	}
	id, err := store.CreateUser(ctx, tid, *email, auth.Role(*role), hash)
	if err != nil {
		log.Fatalf("create user: %v", err)
	}
	fmt.Println("created user", id, *email, *role)
}

func setPassword(ctx context.Context, store *auth.Store, args []string) {
	fs := flag.NewFlagSet("set-password", flag.ExitOnError)
	email := fs.String("email", "", "email")
	password := fs.String("password", os.Getenv("GP_PASSWORD"), "password")
	_ = fs.Parse(args)
	hash, err := auth.HashPassword(*password, auth.BcryptCost)
	if err != nil {
		log.Fatalf("password: %v", err)
	}
	if err := store.SetPassword(ctx, *email, hash); err != nil {
		log.Fatalf("set password: %v", err)
	}
	fmt.Println("password updated; all sessions of this user were revoked")
}

func listUsers(ctx context.Context, pool *pgxpool.Pool) {
	rows, err := pool.Query(ctx, `
		SELECT email, role, status, last_login_at FROM users ORDER BY email`)
	if err != nil {
		log.Fatalf("list: %v", err)
	}
	defer rows.Close()
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tROLE\tSTATUS\tLAST LOGIN")
	for rows.Next() {
		var email, role, status string
		var last *time.Time
		if err := rows.Scan(&email, &role, &status, &last); err != nil {
			log.Fatal(err)
		}
		ll := "-"
		if last != nil {
			ll = last.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", email, role, status, ll)
	}
	_ = tw.Flush()
}
