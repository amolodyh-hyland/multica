package main

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type patRollbackErrorRow struct{ err error }

func (r patRollbackErrorRow) Scan(...any) error { return r.err }

type patRollbackErrorReader struct{ err error }

func (r patRollbackErrorReader) QueryRow(context.Context, string, ...any) pgx.Row {
	return patRollbackErrorRow{r.err}
}

func TestPATScopesRollbackFailsClosedOnInspectionError(t *testing.T) {
	want := errors.New("synthetic catalog failure")
	if err := refusePublicAPIPATScopesRollbackWith(context.Background(), patRollbackErrorReader{want}); !errors.Is(err, want) {
		t.Fatalf("inspection error = %v, want refusal wrapping %v", err, want)
	}
}

func TestPATScopesRollbackPreservesForkGrantsAndLedger(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("integration test requires Postgres at DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "pat_rollback_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Errorf("drop fixture schema: %v", err)
		}
	})
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 2 // runner pins one connection; its hook uses the other.
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `
		CREATE TABLE personal_access_token (
			id TEXT PRIMARY KEY, scopes TEXT[] NOT NULL DEFAULT '{}',
			scope_workspace_id UUID, workspace_id UUID
		);
		INSERT INTO personal_access_token VALUES (
			'public-token', ARRAY['issues:read'], '11111111-1111-4111-8111-111111111111', NULL
		);
		CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now());
		INSERT INTO schema_migrations(version) VALUES ('795_personal_access_token_scopes');
	`); err != nil {
		t.Fatal(err)
	}
	lockID := uuid.New()
	opts := runOptions{
		Direction: "down", Files: []string{filepath.Join("..", "..", "migrations", "795_personal_access_token_scopes.down.sql")},
		SchemaMigrationsTable: schema + ".schema_migrations",
		AdvisoryLockKey:       int64(binary.BigEndian.Uint64(lockID[:8])), Hooks: hooksForDirection("down"),
	}
	if err := runMigrations(ctx, pool, opts); err == nil || !strings.Contains(err.Error(), "cannot roll back personal access token scopes") {
		t.Fatalf("rollback error = %v, want scope-ownership refusal", err)
	}
	var scopes []string
	var binding string
	var applicationUnbound, recorded bool
	if err := pool.QueryRow(ctx, `SELECT scopes, scope_workspace_id::text, workspace_id IS NULL FROM personal_access_token WHERE id='public-token'`).Scan(&scopes, &binding, &applicationUnbound); err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 1 || scopes[0] != "issues:read" || binding != "11111111-1111-4111-8111-111111111111" || !applicationUnbound {
		t.Fatalf("grant changed: scopes=%v binding=%q applicationUnbound=%t", scopes, binding, applicationUnbound)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='795_personal_access_token_scopes')`).Scan(&recorded); err != nil || !recorded {
		t.Fatalf("ledger preserved=%t err=%v", recorded, err)
	}
	// Model an upstream-only schema after checking the fork data is intact.
	if _, err := pool.Exec(ctx, `DELETE FROM personal_access_token; ALTER TABLE personal_access_token DROP COLUMN scope_workspace_id`); err != nil {
		t.Fatal(err)
	}
	if err := runMigrations(ctx, pool, opts); err != nil {
		t.Fatalf("upstream-only rollback: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='795_personal_access_token_scopes')`).Scan(&recorded); err != nil || recorded {
		t.Fatalf("upstream-only ledger preserved=%t err=%v, want removed", recorded, err)
	}
}
