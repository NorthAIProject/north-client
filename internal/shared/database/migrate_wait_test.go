package database_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/shared/database"
)

// The worker is a release of its own and can start before the web release has
// migrated. It must not take jobs until then.
func TestWaitForMigrations(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = os.Getenv("DATABASE_URL")
	}
	if url == "" {
		t.Skip("no TEST_DATABASE_URL or DATABASE_URL set; skipping database test")
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	admin, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	defer func() { _ = admin.Close() }()
	const dbName = "north_wait_check"
	if _, err = admin.ExecContext(ctx, `DROP DATABASE IF EXISTS `+dbName+` WITH (FORCE)`); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err = admin.ExecContext(ctx, `CREATE DATABASE `+dbName); err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), `DROP DATABASE IF EXISTS `+dbName+` WITH (FORCE)`)
	})
	targetURL := swapDatabase(url, dbName)

	if err = database.WaitForMigrations(ctx, targetURL, 200*time.Millisecond, log); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("on an empty database: got %v, want a timeout", err)
	}

	done := make(chan error, 1)
	go func() { done <- database.WaitForMigrations(ctx, targetURL, time.Minute, log) }()
	select {
	case err = <-done:
		t.Fatalf("returned before anything was migrated: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err = database.Migrate(ctx, targetURL); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err = <-done; err != nil {
		t.Fatalf("after the migration: %v", err)
	}

	target, err := sql.Open("pgx", targetURL)
	if err != nil {
		t.Fatalf("open target: %v", err)
	}
	defer func() { _ = target.Close() }()

	// A rollback leaves the database ahead of the image.
	if _, err = target.ExecContext(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (99990101000000, true)`); err != nil {
		t.Fatalf("stage a newer version: %v", err)
	}
	if err = database.WaitForMigrations(ctx, targetURL, 5*time.Second, log); err != nil {
		t.Fatalf("with the database ahead: %v", err)
	}

	// Only one missing, below the highest: still not this binary's schema.
	if _, err = target.ExecContext(ctx, `DELETE FROM goose_db_version WHERE version_id = 21`); err != nil {
		t.Fatalf("stage a missing version: %v", err)
	}
	if err = database.WaitForMigrations(ctx, targetURL, 200*time.Millisecond, log); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("with one missing: got %v, want a timeout", err)
	}
}
