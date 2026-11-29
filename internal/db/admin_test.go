package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenMigratesLegacyUsersAndRegistrationsSafely(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")

	// Construct a pre-Phase 3 database directly so we test upgrading old CHECK
	// constraints on users and supplier_registrations without losing data or
	// breaking foreign-key references.
	conn, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	conn.SetMaxOpenConns(1)

	legacyDDL := `
		CREATE TABLE users (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			phone      TEXT    NOT NULL UNIQUE,
			role       TEXT    NOT NULL CHECK (role IN ('buyer', 'seller')),
			created_at INTEGER NOT NULL
		);
		CREATE TABLE supplier_registrations (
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
		);
		CREATE TABLE registration_documents (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			registration_id INTEGER NOT NULL REFERENCES supplier_registrations (id) ON DELETE CASCADE,
			doc_type        TEXT    NOT NULL CHECK (doc_type IN ('business_license', 'national_id_card')),
			file_path       TEXT    NOT NULL,
			original_name   TEXT    NOT NULL,
			uploaded_at     INTEGER NOT NULL
		);
		INSERT INTO users (id, phone, role, created_at) VALUES (10, '9139990001', 'seller', 1000);
		INSERT INTO supplier_registrations (id, user_id, status, legal_name, submitted_at, created_at, updated_at)
			VALUES (5, 10, 'submitted', 'Legacy Co', 1001, 1000, 1001);
		INSERT INTO registration_documents (id, registration_id, doc_type, file_path, original_name, uploaded_at)
			VALUES (1, 5, 'business_license', 'legacy.png', 'license.png', 1002);
	`
	if _, err := conn.Exec(legacyDDL); err != nil {
		conn.Close()
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	// Open twice to verify migration and idempotency.
	for _, pass := range []string{"first open", "second open"} {
		store, err := Open(path)
		if err != nil {
			t.Fatalf("%s: Open migrated db: %v", pass, err)
		}

		// Verify foreign key integrity across all tables.
		rows, err := store.conn.QueryContext(ctx, "PRAGMA foreign_key_check")
		if err != nil {
			store.Close()
			t.Fatalf("%s: pragma foreign_key_check: %v", pass, err)
		}
		if rows.Next() {
			rows.Close()
			store.Close()
			t.Fatalf("%s: foreign_key_check reported broken references", pass)
		}
		rows.Close()

		// Existing seller and dossier + documents must remain intact.
		u, err := store.UserByID(ctx, 10)
		if err != nil || u.Phone != "9139990001" || !u.IsActive {
			store.Close()
			t.Fatalf("%s: legacy user lost or invalid: %+v, err=%v", pass, u, err)
		}

		reg, err := store.Registration(ctx, 5)
		if err != nil || reg.LegalName != "Legacy Co" || len(reg.Documents) != 1 {
			store.Close()
			t.Fatalf("%s: legacy registration/docs lost: %+v, err=%v", pass, reg, err)
		}

		if err := store.Close(); err != nil {
			t.Fatalf("%s: close db: %v", pass, err)
		}
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer store.Close()

	// New 'admin' role and 'suspended' registration status must now be allowed.
	admin, err := store.EnsureAdminUser(ctx, "9190000001", "hash", time.Now().Unix())
	if err != nil {
		t.Fatalf("EnsureAdminUser after migration: %v", err)
	}
	if admin.Role != "admin" {
		t.Fatalf("admin.Role = %q, want admin", admin.Role)
	}

	updated, err := store.AdminUpdateRegistrationStatus(ctx, 5, RegistrationSuspended, "missing tax cert", admin.ID, time.Now().Unix())
	if err != nil {
		t.Fatalf("AdminUpdateRegistrationStatus suspended: %v", err)
	}
	if updated.Status != RegistrationSuspended || updated.StatusReason != "missing tax cert" {
		t.Fatalf("unexpected updated registration: %+v", updated)
	}
}
