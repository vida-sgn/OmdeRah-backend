package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenMigratesLegacyUsersAuthColumns(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "omderah.db")

	store, err := Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	for _, stmt := range []string{
		"DROP INDEX IF EXISTS users_email_idx",
		"ALTER TABLE users DROP COLUMN email",
		"ALTER TABLE users DROP COLUMN password_hash",
		"ALTER TABLE users DROP COLUMN email_verified_at",
	} {
		if _, err := store.conn.Exec(stmt); err != nil {
			t.Fatalf("drop column (%s): %v", stmt, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	migrated, err := Open(path)
	if err != nil {
		t.Fatalf("reopen migrated db: %v", err)
	}
	defer migrated.Close()

	user, err := migrated.UserByPhone(ctx, "9120000000")
	if err != nil {
		t.Fatalf("UserByPhone after migration: %v", err)
	}
	if user.Email != "" || user.PasswordHash != "" || user.EmailVerifiedAt != nil {
		t.Fatalf("unexpected defaults after migration: %+v", user)
	}
}

func TestAuthTokenLifecycleAndExpiration(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	now := time.Now().Unix()

	user, err := store.UpsertUser(ctx, "9135550001", "buyer", now)
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	if err := store.PrepareEmailVerification(ctx, user.ID, "buyer@example.com", "hash-1", now-10, now-20); err != nil {
		t.Fatalf("PrepareEmailVerification expired: %v", err)
	}
	if _, err := store.VerifyEmailWithToken(ctx, "hash-1", now); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("VerifyEmailWithToken expired = %v, want ErrTokenExpired", err)
	}

	if err := store.PrepareEmailVerification(ctx, user.ID, "buyer@example.com", "hash-2", now+3600, now); err != nil {
		t.Fatalf("PrepareEmailVerification fresh: %v", err)
	}
	verified, err := store.VerifyEmailWithToken(ctx, "hash-2", now)
	if err != nil {
		t.Fatalf("VerifyEmailWithToken fresh: %v", err)
	}
	if verified.Email != "buyer@example.com" || verified.EmailVerifiedAt == nil {
		t.Fatalf("expected verified email, got %+v", verified)
	}
	if _, err := store.VerifyEmailWithToken(ctx, "hash-2", now); !errors.Is(err, ErrTokenUsed) {
		t.Fatalf("VerifyEmailWithToken reused = %v, want ErrTokenUsed", err)
	}
}
