// The expiry lane changes only monitor-owned scheduling switches. It does not
// probe upstream accounts or take business concurrency slots.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

type rowQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func expire(ctx context.Context, db rowQuery) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var n int
	err := db.QueryRowContext(ctx, "SELECT expire_group_rate_limit_429()").Scan(&n)
	return n, err
}

func main() {
	dsn := flag.String("dsn", "", "PostgreSQL connection string (use a local peer-authenticated socket)")
	interval := flag.Duration("interval", time.Second, "expiry polling interval")
	once := flag.Bool("once", false, "perform one expiry pass and exit")
	flag.Parse()
	if *dsn == "" || *interval < 100*time.Millisecond || *interval > time.Minute {
		log.Fatal("dsn is required; interval must be between 100ms and 1m")
	}
	db, err := sql.Open("postgres", *dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(10 * time.Minute)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *once {
		n, err := expire(ctx, db)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("EXPIRE restored=%d exit=0\n", n)
		return
	}
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	log.Print("429 scheduling-switch expiry lane started")
	for {
		if n, err := expire(ctx, db); err != nil {
			if ctx.Err() == nil {
				log.Printf("429 scheduling-switch expiry failed: %v", err)
			}
		} else if n > 0 {
			log.Printf("429 scheduling-switch expiry reconciled=%d", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
