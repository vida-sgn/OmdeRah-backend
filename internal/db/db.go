// Package db owns the SQLite database file, its schema and the seed rows that
// back the OmdeRah marketplace.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	_ "modernc.org/sqlite" // registers the pure Go "sqlite" driver
)

// ErrNotFound is returned by the single-row lookups when nothing matches.
var ErrNotFound = errors.New("not found")

// Store wraps the SQLite connection pool.
type Store struct {
	conn *sql.DB
}

// schema is applied on every start; every statement is idempotent.
var schema = []string{
	`CREATE TABLE IF NOT EXISTS categories (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		slug          TEXT    NOT NULL UNIQUE,
		title         TEXT    NOT NULL,
		product_count INTEGER NOT NULL DEFAULT 0,
		sort_order    INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE IF NOT EXISTS products (
		id                INTEGER PRIMARY KEY,
		title             TEXT    NOT NULL,
		supplier_name     TEXT    NOT NULL,
		supplier_location TEXT    NOT NULL,
		province          TEXT    NOT NULL,
		min_order_value   INTEGER NOT NULL DEFAULT 0,
		min_order_label   TEXT    NOT NULL,
		price_from        INTEGER NOT NULL DEFAULT 0,
		unit              TEXT    NOT NULL,
		badge             TEXT    NOT NULL DEFAULT '',
		badge_variant     TEXT    NOT NULL DEFAULT '',
		image_url         TEXT    NOT NULL DEFAULT '',
		rating_value      REAL    NOT NULL DEFAULT 0,
		ready_to_ship     INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS products_province_idx ON products (province)`,
	`CREATE INDEX IF NOT EXISTS products_price_idx ON products (price_from)`,
	`CREATE TABLE IF NOT EXISTS suppliers (
		id             INTEGER PRIMARY KEY,
		name           TEXT    NOT NULL,
		description    TEXT    NOT NULL,
		response_time  TEXT    NOT NULL,
		experience     TEXT    NOT NULL,
		products_count INTEGER NOT NULL DEFAULT 0,
		rating         REAL    NOT NULL DEFAULT 0,
		image_url      TEXT    NOT NULL DEFAULT '',
		province       TEXT    NOT NULL DEFAULT '',
		city           TEXT    NOT NULL DEFAULT ''
	)`,
	// users are created by a successful OTP login, never by a password.
	`CREATE TABLE IF NOT EXISTS users (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		phone      TEXT    NOT NULL UNIQUE,
		role       TEXT    NOT NULL CHECK (role IN ('buyer', 'seller')),
		created_at INTEGER NOT NULL
	)`,
	// otp_codes keeps the login codes; timestamps are unix seconds.
	`CREATE TABLE IF NOT EXISTS otp_codes (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		phone      TEXT    NOT NULL,
		code       TEXT    NOT NULL,
		role       TEXT    NOT NULL CHECK (role IN ('buyer', 'seller')),
		expires_at INTEGER NOT NULL,
		attempts   INTEGER NOT NULL DEFAULT 0,
		used       INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS otp_codes_phone_idx ON otp_codes (phone, used)`,
	// supplier_registrations holds one onboarding dossier per seller account;
	// each group of columns is written by one step of the wizard
	// (app/(auth)/supplier-register/*).
	`CREATE TABLE IF NOT EXISTS supplier_registrations (
		id                    INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id               INTEGER NOT NULL UNIQUE,
		status                TEXT    NOT NULL DEFAULT 'draft'
			CHECK (status IN ('draft', 'submitted', 'under_review', 'approved', 'rejected')),
		legal_name            TEXT    NOT NULL DEFAULT '',
		business_type         TEXT    NOT NULL DEFAULT '',
		national_id           TEXT    NOT NULL DEFAULT '',
		economic_code         TEXT    NOT NULL DEFAULT '',
		chamber_reg_no        TEXT    NOT NULL DEFAULT '',
		activity_field        TEXT    NOT NULL DEFAULT '',
		representative_name   TEXT    NOT NULL DEFAULT '',
		representative_role   TEXT    NOT NULL DEFAULT '',
		representative_mobile TEXT    NOT NULL DEFAULT '',
		landline              TEXT    NOT NULL DEFAULT '',
		owner_name            TEXT    NOT NULL DEFAULT '',
		owner_national_code   TEXT    NOT NULL DEFAULT '',
		province              TEXT    NOT NULL DEFAULT '',
		city                  TEXT    NOT NULL DEFAULT '',
		address               TEXT    NOT NULL DEFAULT '',
		warehouse_name        TEXT    NOT NULL DEFAULT '',
		postal_code           TEXT    NOT NULL DEFAULT '',
		warehouse_lat         REAL,
		warehouse_lng         REAL,
		submitted_at          INTEGER,
		created_at            INTEGER NOT NULL,
		updated_at            INTEGER NOT NULL
	)`,
	// registration_documents keeps the uploaded licence and ID card; the files
	// themselves live in backend/uploads (gitignored).
	`CREATE TABLE IF NOT EXISTS registration_documents (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		registration_id INTEGER NOT NULL REFERENCES supplier_registrations (id) ON DELETE CASCADE,
		doc_type        TEXT    NOT NULL
			CHECK (doc_type IN ('business_license', 'national_id_card')),
		file_path       TEXT    NOT NULL,
		original_name   TEXT    NOT NULL,
		uploaded_at     INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS registration_documents_registration_idx
		ON registration_documents (registration_id, doc_type)`,
}

// Open opens (creating it when missing) the SQLite database at path, applies the
// schema and seeds the table rows on first run.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", path)

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}

	// A single connection keeps this simple scaffold free of SQLITE_BUSY.
	conn.SetMaxOpenConns(1)

	store := &Store{conn: conn}
	if err := store.migrate(context.Background()); err != nil {
		conn.Close()
		return nil, err
	}

	return store, nil
}

// Close releases the underlying connection pool.
func (s *Store) Close() error {
	return s.conn.Close()
}

// migrate creates the schema and runs the seeders, all in one transaction.
func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()

	for _, statement := range schema {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply schema: %w", err)
		}
	}

	seeders := []func(context.Context, *sql.Tx) error{ensureCategories, ensureProducts, ensureSuppliers}
	for _, seed := range seeders {
		if err := seed(ctx, tx); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}

	return nil
}

// queryBuilder accumulates the WHERE clauses shared by the list endpoints.
type queryBuilder struct {
	clauses []string
	args    []any
}

// add appends one clause with its arguments.
func (b *queryBuilder) add(clause string, args ...any) {
	b.clauses = append(b.clauses, clause)
	b.args = append(b.args, args...)
}

// where renders the clauses as a WHERE statement, or "" when nothing was added.
func (b *queryBuilder) where() string {
	if len(b.clauses) == 0 {
		return ""
	}

	return " WHERE " + strings.Join(b.clauses, " AND ")
}

// page returns the SQL arguments followed by the LIMIT and OFFSET values.
func (b *queryBuilder) page(limit, offset int) []any {
	args := make([]any, 0, len(b.args)+2)
	args = append(args, b.args...)

	return append(args, limit, offset)
}
