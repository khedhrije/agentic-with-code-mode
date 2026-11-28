// Package store owns the "app" schema: connection handling, migrations
// and repositories. Every method takes a context and returns wrapped errors.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers the pgx5:// driver
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/jmoiron/sqlx"

	codeme "github.com/codemode/codemode"
	"github.com/codemode/codemode/internal/config"
)

// Store wraps the sqlx connection pool.
type Store struct {
	DB  *sqlx.DB
	dsn string
}

// New connects to Postgres (retrying while the container boots), applies
// migrations and returns the store.
func New(ctx context.Context, cfg config.DBConfig) (*Store, error) {
	var db *sqlx.DB
	var lastErr error
	for attempt := 0; attempt < 30; attempt++ {
		db, lastErr = sqlx.ConnectContext(ctx, "pgx", cfg.DSN) // Connect pings
		if lastErr == nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("connect database: %w", lastErr)
	}
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	s := &Store{DB: db, dsn: cfg.DSN}
	if err := s.Migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the connection pool.
func (s *Store) Close() error { return s.DB.Close() }

// Ping verifies the connection.
func (s *Store) Ping(ctx context.Context) error { return s.DB.PingContext(ctx) }

// Migrate applies every pending migration from migrations/.
func (s *Store) Migrate() error {
	src, err := iofs.New(codeme.MigrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("migrations source: %w", err)
	}
	dbURL, err := pgxURL(s.dsn)
	if err != nil {
		return err
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, dbURL)
	if err != nil {
		return fmt.Errorf("migrate instance: %w", err)
	}
	defer m.Close()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// pgxURL converts a postgres:// DSN to the pgx5:// form expected by the
// golang-migrate pgx/v5 driver.
func pgxURL(dsn string) (string, error) {
	switch {
	case strings.HasPrefix(dsn, "postgres://"):
		return "pgx5://" + strings.TrimPrefix(dsn, "postgres://"), nil
	case strings.HasPrefix(dsn, "postgresql://"):
		return "pgx5://" + strings.TrimPrefix(dsn, "postgresql://"), nil
	default:
		return "", errors.New("dsn must be a URL like postgres://user:pass@host:5432/db")
	}
}
