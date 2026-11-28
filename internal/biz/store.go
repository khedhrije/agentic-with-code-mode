package biz

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/jmoiron/sqlx"

	"github.com/codemode/codemode/internal/config"
)

// Store is the business data access layer.
type Store struct {
	DB *sqlx.DB
}

// New connects to Postgres with retries and returns the store.
func New(ctx context.Context, cfg config.DBConfig) (*Store, error) {
	var db *sqlx.DB
	var lastErr error
	for attempt := 0; attempt < 30; attempt++ {
		db, lastErr = sqlx.ConnectContext(ctx, "pgx", cfg.DSN)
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
		return nil, fmt.Errorf("biz: connect database: %w", lastErr)
	}
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	return &Store{DB: db}, nil
}

// Close releases the pool.
func (s *Store) Close() error { return s.DB.Close() }

// Ping verifies the connection.
func (s *Store) Ping(ctx context.Context) error { return s.DB.PingContext(ctx) }

// ErrNotFound means the requested business entity does not exist.
var ErrNotFound = errors.New("biz: not found")

func errNotFound() error { return sql.ErrNoRows }

func wrapNotFound(op string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s: %w", op, ErrNotFound)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// Query builder helpers for dynamic filters ------------------------------

type whereBuilder struct {
	clauses []string
	args    []any
}

func (w *whereBuilder) add(clause string, arg any) {
	w.args = append(w.args, arg)
	w.clauses = append(w.clauses, fmt.Sprintf(clause, len(w.args)))
}

func (w *whereBuilder) addRaw(clause string) {
	w.clauses = append(w.clauses, clause)
}

func (w *whereBuilder) sql() string {
	if len(w.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.clauses, " AND ")
}
