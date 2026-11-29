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

// seedEpoch is the newest date the buyer seed rows carry — 12 Mehr 1405
// (2026-10-04) as unix seconds. The other seed dates are offsets from it, so
// the seeded lists keep the order of the frontend arrays they mirror.
const seedEpoch = 1791072000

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
		ready_to_ship     INTEGER NOT NULL DEFAULT 0,
		-- category holds the title of one GET /api/categories row; the seeded
		-- rows are backfilled by ensureProducts and databases created before
		-- this column existed get it from ensureProductCategory.
		category          TEXT    NOT NULL DEFAULT '',
		-- created_by links a product to the seller account that published it
		-- through POST /api/seller/products; the seeded catalogue keeps NULL.
		-- Databases created before this column existed get it from
		-- ensureProductOwner.
		created_by        INTEGER,
		status            TEXT    NOT NULL DEFAULT 'approved'
			CHECK (status IN ('pending', 'approved', 'hidden'))
	)`,
	`CREATE INDEX IF NOT EXISTS products_province_idx ON products (province)`,
	`CREATE INDEX IF NOT EXISTS products_price_idx ON products (price_from)`,
	// products_category_idx is created by ensureProductCategory, after the column
	// exists: a database of the previous release has no category yet, and an
	// index on it here would fail the whole schema run before the migration.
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
	// users holds marketplace buyer, seller, and admin accounts.
	`CREATE TABLE IF NOT EXISTS users (
		id                INTEGER PRIMARY KEY AUTOINCREMENT,
		phone             TEXT    NOT NULL UNIQUE,
		email             TEXT    NOT NULL DEFAULT '',
		password_hash     TEXT    NOT NULL DEFAULT '',
		email_verified_at INTEGER,
		role              TEXT    NOT NULL CHECK (role IN ('buyer', 'seller', 'admin')),
		is_active         INTEGER NOT NULL DEFAULT 1,
		created_at        INTEGER NOT NULL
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
	// auth_tokens holds hashed single-use tokens for email verification and
	// password reset flows.
	`CREATE TABLE IF NOT EXISTS auth_tokens (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		token_hash   TEXT    NOT NULL UNIQUE,
		purpose      TEXT    NOT NULL CHECK (purpose IN ('email_verify', 'password_reset')),
		target_email TEXT    NOT NULL DEFAULT '',
		expires_at   INTEGER NOT NULL,
		used_at      INTEGER,
		created_at   INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS auth_tokens_user_purpose_idx
		ON auth_tokens (user_id, purpose, used_at)`,
	// supplier_registrations holds one onboarding dossier per seller account;
	// each group of columns is written by one step of the wizard
	// (app/(auth)/supplier-register/*).
	`CREATE TABLE IF NOT EXISTS supplier_registrations (
		id                    INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id               INTEGER NOT NULL UNIQUE,
		status                TEXT    NOT NULL DEFAULT 'draft'
			CHECK (status IN ('draft', 'submitted', 'under_review', 'approved', 'rejected', 'suspended')),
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
		-- tracking_code is the reference the applicant quotes to support
		-- ("OMD-1405-000001"); it is stamped on submit and stays empty on a
		-- draft. Databases created before this column existed get it from
		-- ensureRegistrationTracking.
		tracking_code         TEXT    NOT NULL DEFAULT '',
		status_reason         TEXT    NOT NULL DEFAULT '',
		reviewed_at           INTEGER,
		reviewed_by           INTEGER,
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
	// buy_requests mirrors the BUY_REQUESTS array of the home page: one row per
	// wholesale demand a buyer publishes.
	`CREATE TABLE IF NOT EXISTS buy_requests (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		buyer_id     INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		title        TEXT    NOT NULL,
		category     TEXT    NOT NULL DEFAULT '',
		amount_label TEXT    NOT NULL,
		city         TEXT    NOT NULL,
		status       TEXT    NOT NULL,
		is_urgent    INTEGER NOT NULL DEFAULT 0,
		offers_count INTEGER NOT NULL DEFAULT 0,
		created_at   INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS buy_requests_buyer_idx ON buy_requests (buyer_id, created_at)`,
	// orders mirrors the ORDERS array of the buyer dashboard: the four delivery
	// stages are the only statuses. negotiation_id links an order placed from an
	// agreed thread to that thread (UNIQUE, so a thread has at most one order);
	// the seeded rows and databases created before this column keep NULL.
	`CREATE TABLE IF NOT EXISTS orders (
		id                INTEGER PRIMARY KEY,
		order_number      TEXT    NOT NULL UNIQUE,
		buyer_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		negotiation_id    INTEGER REFERENCES negotiations (id) ON DELETE SET NULL,
		product_id        INTEGER REFERENCES products (id) ON DELETE SET NULL,
		product_title     TEXT    NOT NULL,
		unit_price        INTEGER NOT NULL DEFAULT 0,
		image_url         TEXT    NOT NULL DEFAULT '',
		supplier_name     TEXT    NOT NULL,
		supplier_location TEXT    NOT NULL,
		quantity_label    TEXT    NOT NULL,
		total_price       INTEGER NOT NULL DEFAULT 0,
		status            TEXT    NOT NULL
			CHECK (status IN ('producing', 'loaded', 'transit', 'delivered')),
		created_at        INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS orders_buyer_idx ON orders (buyer_id, status)`,
	// saved_products is the buyer bookmark list of the product page: one row per
	// (buyer, product) pair, newest first when listed.
	`CREATE TABLE IF NOT EXISTS saved_products (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		buyer_id   INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		product_id INTEGER NOT NULL REFERENCES products (id) ON DELETE CASCADE,
		saved_at   INTEGER NOT NULL,
		UNIQUE (buyer_id, product_id)
	)`,
	`CREATE INDEX IF NOT EXISTS saved_products_buyer_idx ON saved_products (buyer_id, saved_at DESC)`,
	// negotiations mirrors the NEGOTIATIONS array of the buyer negotiations
	// page (app/(dashboard)/buyer/negotiations/page.tsx): one thread per deal.
	// The money fields are stored, never recomputed, and the seller dashboard
	// reads the same rows from the seller side.
	`CREATE TABLE IF NOT EXISTS negotiations (
		id                INTEGER PRIMARY KEY AUTOINCREMENT,
		code              TEXT    NOT NULL UNIQUE,
		invoice_code      TEXT    NOT NULL,
		buyer_id          INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
		seller_id         INTEGER REFERENCES users (id) ON DELETE SET NULL,
		product_id        INTEGER REFERENCES products (id) ON DELETE SET NULL,
		product_title     TEXT    NOT NULL,
		supplier_name     TEXT    NOT NULL,
		rep_name          TEXT    NOT NULL,
		location          TEXT    NOT NULL,
		base_price        INTEGER NOT NULL DEFAULT 0,
		last_offer_price  INTEGER NOT NULL DEFAULT 0,
		unit_weight_label TEXT    NOT NULL,
		bags_text         TEXT    NOT NULL,
		status            TEXT    NOT NULL
			CHECK (status IN ('negotiating', 'agreed', 'expired')),
		status_label      TEXT    NOT NULL,
		discount_percent  TEXT    NOT NULL,
		savings_amount    INTEGER NOT NULL DEFAULT 0,
		goods_total       INTEGER NOT NULL DEFAULT 0,
		shipping_cost     INTEGER NOT NULL DEFAULT 0,
		final_amount      INTEGER NOT NULL DEFAULT 0,
		image_url         TEXT    NOT NULL DEFAULT '',
		is_archived       INTEGER NOT NULL DEFAULT 0,
		created_at        INTEGER NOT NULL,
		updated_at        INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS negotiations_buyer_idx
		ON negotiations (buyer_id, is_archived, created_at)`,
	`CREATE INDEX IF NOT EXISTS negotiations_seller_idx
		ON negotiations (seller_id, is_archived, created_at)`,
	// negotiation_messages is the chat thread of one negotiation; the bubble
	// shapes come from components/chat/MessageBubble.tsx.
	`CREATE TABLE IF NOT EXISTS negotiation_messages (
		id             INTEGER PRIMARY KEY AUTOINCREMENT,
		negotiation_id INTEGER NOT NULL REFERENCES negotiations (id) ON DELETE CASCADE,
		sender_role    TEXT    NOT NULL CHECK (sender_role IN ('buyer', 'seller')),
		sender_name    TEXT    NOT NULL,
		body           TEXT    NOT NULL,
		created_at     INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS negotiation_messages_negotiation_idx
		ON negotiation_messages (negotiation_id, created_at)`,
	// negotiation_proposals holds the price offers of both parties; the card
	// shape comes from components/chat/ProposalCard.tsx.
	`CREATE TABLE IF NOT EXISTS negotiation_proposals (
		id             INTEGER PRIMARY KEY AUTOINCREMENT,
		negotiation_id INTEGER NOT NULL REFERENCES negotiations (id) ON DELETE CASCADE,
		offered_by     TEXT    NOT NULL CHECK (offered_by IN ('buyer', 'seller')),
		price          INTEGER NOT NULL,
		quantity_label TEXT    NOT NULL,
		status         TEXT    NOT NULL DEFAULT 'pending'
			CHECK (status IN ('pending', 'accepted', 'rejected')),
		created_at     INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS negotiation_proposals_negotiation_idx
		ON negotiation_proposals (negotiation_id, created_at)`,
	// seller_stats, seller_chart_points and seller_funnel carry the showcase
	// blocks of the seller dashboard
	// (app/(dashboard)/seller/dashboard/page.tsx). They are seeded verbatim
	// from that page: the figures describe Torob traffic and bot negotiation
	// history, which this backend can not compute, so they are display data,
	// not aggregates.
	`CREATE TABLE IF NOT EXISTS seller_stats (
		key      TEXT NOT NULL UNIQUE,
		label    TEXT NOT NULL,
		value    TEXT NOT NULL,
		unit     TEXT NOT NULL,
		delta    TEXT NOT NULL,
		footnote TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS seller_chart_points (
		day           TEXT    NOT NULL UNIQUE,
		x             INTEGER NOT NULL,
		mehr_y        INTEGER NOT NULL,
		shahrivar_y   INTEGER NOT NULL,
		mehr_ton      TEXT    NOT NULL,
		shahrivar_ton TEXT    NOT NULL,
		growth        TEXT    NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS seller_funnel (
		label TEXT    NOT NULL UNIQUE,
		value TEXT    NOT NULL,
		width INTEGER NOT NULL
	)`,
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

	// The owner column and its index are added after the schema pass, because
	// a database created by an earlier start already has the products table
	// without created_by.
	if err := ensureProductOwner(ctx, tx); err != nil {
		return err
	}

	// Same for the category of a product and the tracking code of a submitted
	// supplier dossier.
	if err := ensureProductCategory(ctx, tx); err != nil {
		return err
	}
	if err := ensureRegistrationTracking(ctx, tx); err != nil {
		return err
	}

	// The same holds for the order link to the negotiation it was placed from.
	if err := ensureOrderNegotiation(ctx, tx); err != nil {
		return err
	}

	// Phase 2 auth columns on users (email, password_hash, email_verified_at).
	if err := ensureUserAuthColumns(ctx, tx); err != nil {
		return err
	}

	// Phase 3 admin migrations: user active flag + admin role CHECK,
	// supplier_registrations moderation columns + suspended CHECK, and
	// products moderation status.
	if err := ensureUsersAdminMigration(ctx, tx); err != nil {
		return err
	}
	if err := ensureRegistrationAdminMigration(ctx, tx); err != nil {
		return err
	}
	if err := ensureProductModeration(ctx, tx); err != nil {
		return err
	}

	seeders := []func(context.Context, *sql.Tx) error{ensureCategories, ensureProducts, ensureSuppliers}
	for _, seed := range seeders {
		if err := seed(ctx, tx); err != nil {
			return err
		}
	}

	// The buy requests and the orders belong to the seeded dev buyer, so that
	// account is created first and its id is shared by both seeders.
	buyerID, err := ensureSeedBuyer(ctx, tx)
	if err != nil {
		return err
	}
	if err := ensureBuyRequests(ctx, tx, buyerID); err != nil {
		return err
	}
	if err := ensureOrders(ctx, tx, buyerID); err != nil {
		return err
	}

	// The negotiations need both parties: the seeded buyer above and the seeded
	// seller, which is created when it is missing.
	sellerID, err := ensureSeedSeller(ctx, tx)
	if err != nil {
		return err
	}
	if err := ensureNegotiations(ctx, tx, buyerID, sellerID); err != nil {
		return err
	}

	// The seller dashboard showcase rows and the submitted supplier dossier
	// of the seeded seller make GET /api/seller/dashboard and
	// POST /api/seller/products reachable right after a fresh start.
	if err := ensureSellerDashboard(ctx, tx); err != nil {
		return err
	}
	if err := ensureSeedSellerRegistration(ctx, tx, sellerID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}

	return nil
}

// ensureProductOwner adds the nullable products.created_by column to databases
// created before it existed and indexes it. SQLite has no
// "ADD COLUMN IF NOT EXISTS", so the column list is inspected first; existing
// rows keep NULL, nothing is rewritten.
func ensureProductOwner(ctx context.Context, tx *sql.Tx) error {
	hasColumn, err := tableHasColumn(ctx, tx, "products", "created_by")
	if err != nil {
		return err
	}

	if !hasColumn {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE products ADD COLUMN created_by INTEGER"); err != nil {
			return fmt.Errorf("add products.created_by: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS products_created_by_idx ON products (created_by)`,
	); err != nil {
		return fmt.Errorf("index products.created_by: %w", err)
	}

	return nil
}

// ensureProductCategory adds the products.category column to databases created
// before it existed and indexes it. Existing rows start empty; ensureProducts
// backfills the seeded catalogue on every start.
func ensureProductCategory(ctx context.Context, tx *sql.Tx) error {
	hasColumn, err := tableHasColumn(ctx, tx, "products", "category")
	if err != nil {
		return err
	}

	if !hasColumn {
		if _, err := tx.ExecContext(ctx,
			"ALTER TABLE products ADD COLUMN category TEXT NOT NULL DEFAULT ''",
		); err != nil {
			return fmt.Errorf("add products.category: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS products_category_idx ON products (category)`,
	); err != nil {
		return fmt.Errorf("index products.category: %w", err)
	}

	return nil
}

// ensureRegistrationTracking adds the supplier_registrations.tracking_code
// column to databases created before it existed and stamps the code of every
// dossier that already left the draft status, so a submitted registration is
// never without its reference.
func ensureRegistrationTracking(ctx context.Context, tx *sql.Tx) error {
	hasColumn, err := tableHasColumn(ctx, tx, "supplier_registrations", "tracking_code")
	if err != nil {
		return err
	}

	if !hasColumn {
		if _, err := tx.ExecContext(ctx,
			"ALTER TABLE supplier_registrations ADD COLUMN tracking_code TEXT NOT NULL DEFAULT ''",
		); err != nil {
			return fmt.Errorf("add supplier_registrations.tracking_code: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE supplier_registrations SET tracking_code = `+trackingCodeSQL+`
		WHERE tracking_code = '' AND status <> ?`, RegistrationDraft,
	); err != nil {
		return fmt.Errorf("backfill supplier_registrations.tracking_code: %w", err)
	}

	return nil
}

// ensureOrderNegotiation adds the nullable orders.negotiation_id column to
// databases created before it existed and gives it its UNIQUE index, so one
// negotiation can never own two orders. SQLite allows several NULLs under a
// UNIQUE index, so the seeded rows keep working unchanged.
func ensureOrderNegotiation(ctx context.Context, tx *sql.Tx) error {
	hasColumn, err := tableHasColumn(ctx, tx, "orders", "negotiation_id")
	if err != nil {
		return err
	}

	if !hasColumn {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE orders ADD COLUMN negotiation_id INTEGER"); err != nil {
			return fmt.Errorf("add orders.negotiation_id: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`CREATE UNIQUE INDEX IF NOT EXISTS orders_negotiation_idx ON orders (negotiation_id)`,
	); err != nil {
		return fmt.Errorf("index orders.negotiation_id: %w", err)
	}

	return nil
}

// ensureUserAuthColumns adds email, password_hash, and email_verified_at columns
// to existing users tables and indexes non-empty email addresses uniquely.
func ensureUserAuthColumns(ctx context.Context, tx *sql.Tx) error {
	columns := []columnDef{
		{"email", "ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT ''"},
		{"password_hash", "ALTER TABLE users ADD COLUMN password_hash TEXT NOT NULL DEFAULT ''"},
		{"email_verified_at", "ALTER TABLE users ADD COLUMN email_verified_at INTEGER"},
	}

	if err := ensureColumns(ctx, tx, "users", columns); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`CREATE UNIQUE INDEX IF NOT EXISTS users_email_idx ON users (email) WHERE email <> ''`,
	); err != nil {
		return fmt.Errorf("index users.email: %w", err)
	}

	return nil
}

// ensureUsersAdminMigration adds users.is_active and safely rebuilds legacy
// users tables whose CHECK constraint did not yet permit the 'admin' role.
func ensureUsersAdminMigration(ctx context.Context, tx *sql.Tx) error {
	if err := ensureColumns(ctx, tx, "users", []columnDef{
		{"is_active", "ALTER TABLE users ADD COLUMN is_active INTEGER NOT NULL DEFAULT 1"},
	}); err != nil {
		return err
	}

	ddl, err := tableCreateSQL(ctx, tx, "users")
	if err != nil {
		return err
	}
	if strings.Contains(ddl, "'admin'") {
		return nil
	}

	const rebuild = `
		CREATE TABLE users_new (
			id                INTEGER PRIMARY KEY AUTOINCREMENT,
			phone             TEXT    NOT NULL UNIQUE,
			email             TEXT    NOT NULL DEFAULT '',
			password_hash     TEXT    NOT NULL DEFAULT '',
			email_verified_at INTEGER,
			role              TEXT    NOT NULL CHECK (role IN ('buyer', 'seller', 'admin')),
			is_active         INTEGER NOT NULL DEFAULT 1,
			created_at        INTEGER NOT NULL
		);
		INSERT INTO users_new (id, phone, email, password_hash, email_verified_at, role, is_active, created_at)
		SELECT id, phone, email, password_hash, email_verified_at, role, is_active, created_at FROM users;
		DROP TABLE users;
		ALTER TABLE users_new RENAME TO users;
		CREATE UNIQUE INDEX IF NOT EXISTS users_email_idx ON users (email) WHERE email <> '';`

	if _, err := tx.ExecContext(ctx, rebuild); err != nil {
		return fmt.Errorf("rebuild users table for admin role: %w", err)
	}
	return nil
}

// ensureRegistrationAdminMigration adds moderation fields to supplier_registrations
// and safely rebuilds legacy tables to allow the 'suspended' status.
func ensureRegistrationAdminMigration(ctx context.Context, tx *sql.Tx) error {
	if err := ensureColumns(ctx, tx, "supplier_registrations", []columnDef{
		{"status_reason", "ALTER TABLE supplier_registrations ADD COLUMN status_reason TEXT NOT NULL DEFAULT ''"},
		{"reviewed_at", "ALTER TABLE supplier_registrations ADD COLUMN reviewed_at INTEGER"},
		{"reviewed_by", "ALTER TABLE supplier_registrations ADD COLUMN reviewed_by INTEGER"},
	}); err != nil {
		return err
	}

	ddl, err := tableCreateSQL(ctx, tx, "supplier_registrations")
	if err != nil {
		return err
	}
	if strings.Contains(ddl, "'suspended'") {
		return nil
	}

	const rebuild = `
		CREATE TABLE supplier_registrations_new (
			id                    INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id               INTEGER NOT NULL UNIQUE,
			status                TEXT    NOT NULL DEFAULT 'draft'
				CHECK (status IN ('draft', 'submitted', 'under_review', 'approved', 'rejected', 'suspended')),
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
			tracking_code         TEXT    NOT NULL DEFAULT '',
			status_reason         TEXT    NOT NULL DEFAULT '',
			reviewed_at           INTEGER,
			reviewed_by           INTEGER,
			submitted_at          INTEGER,
			created_at            INTEGER NOT NULL,
			updated_at            INTEGER NOT NULL
		);
		INSERT INTO supplier_registrations_new (
			id, user_id, status, legal_name, business_type, national_id, economic_code,
			chamber_reg_no, activity_field, representative_name, representative_role,
			representative_mobile, landline, owner_name, owner_national_code,
			province, city, address, warehouse_name, postal_code, warehouse_lat,
			warehouse_lng, tracking_code, status_reason, reviewed_at, reviewed_by,
			submitted_at, created_at, updated_at
		)
		SELECT
			id, user_id, status, legal_name, business_type, national_id, economic_code,
			chamber_reg_no, activity_field, representative_name, representative_role,
			representative_mobile, landline, owner_name, owner_national_code,
			province, city, address, warehouse_name, postal_code, warehouse_lat,
			warehouse_lng, tracking_code, status_reason, reviewed_at, reviewed_by,
			submitted_at, created_at, updated_at
		FROM supplier_registrations;
		DROP TABLE supplier_registrations;
		ALTER TABLE supplier_registrations_new RENAME TO supplier_registrations;`

	if _, err := tx.ExecContext(ctx, rebuild); err != nil {
		return fmt.Errorf("rebuild supplier_registrations table: %w", err)
	}
	return nil
}

// ensureProductModeration adds products.status to existing tables and indexes it.
func ensureProductModeration(ctx context.Context, tx *sql.Tx) error {
	if err := ensureColumns(ctx, tx, "products", []columnDef{
		{"status", "ALTER TABLE products ADD COLUMN status TEXT NOT NULL DEFAULT 'approved'"},
	}); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS products_status_idx ON products (status)`,
	); err != nil {
		return fmt.Errorf("index products.status: %w", err)
	}

	return nil
}

type columnDef struct {
	name string
	ddl  string
}

func ensureColumns(ctx context.Context, tx *sql.Tx, table string, columns []columnDef) error {
	for _, col := range columns {
		hasColumn, err := tableHasColumn(ctx, tx, table, col.name)
		if err != nil {
			return err
		}
		if !hasColumn {
			if _, err := tx.ExecContext(ctx, col.ddl); err != nil {
				return fmt.Errorf("add %s.%s: %w", table, col.name, err)
			}
		}
	}
	return nil
}

func tableCreateSQL(ctx context.Context, tx *sql.Tx, table string) (string, error) {
	var ddl sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`,
		table,
	).Scan(&ddl)
	if err != nil {
		return "", fmt.Errorf("inspect %s schema: %w", table, err)
	}
	return ddl.String, nil
}

// tableHasColumn reports whether table already carries column.
func tableHasColumn(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false, fmt.Errorf("inspect table %s: %w", table, err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			position int
			name     string
			kind     string
			notNull  int
			fallback sql.NullString
			primary  int
		)

		if err := rows.Scan(&position, &name, &kind, &notNull, &fallback, &primary); err != nil {
			return false, fmt.Errorf("scan column of %s: %w", table, err)
		}

		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate columns of %s: %w", table, err)
	}

	return false, nil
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
