// Command migrate applies Sub2API's embedded migrations without starting the gateway.
// Give it standard PostgreSQL environment variables, not a credential on the command line.
package main

import (
	"context"
	"database/sql"
	"flag"
	"log"
	"os"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	_ "github.com/lib/pq"
)

func main() {
	wantDB := flag.String("expect-database", "", "required name of the target PostgreSQL database")
	timeout := flag.Duration("timeout", 15*time.Minute, "maximum duration")
	flag.Parse()
	if *wantDB == "" || os.Getenv("PGDATABASE") != *wantDB || os.Getenv("PGHOST") == "" || *timeout <= 0 {
		log.Fatal("set PGHOST, PGDATABASE, and the matching -expect-database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	db, err := sql.Open("postgres", "")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	var actualDB string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&actualDB); err != nil {
		log.Fatalf("checking database: %v", err)
	}
	if actualDB != *wantDB {
		log.Fatalf("unexpected database %q", actualDB)
	}
	if err := repository.ApplyMigrations(ctx, db); err != nil {
		log.Fatalf("migration failed: %v", err)
	}
	log.Print("MIGRATIONS OK")
}
