package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// User is a marketplace account identified by its phone number. Timestamps are
// unix seconds, like the rest of the schema.
type User struct {
	ID        int64
	Phone     string
	Role      string
	CreatedAt int64
}

// OTP is a one-time login code issued to a phone number.
type OTP struct {
	ID        int64
	Phone     string
	Code      string
	Role      string
	ExpiresAt int64
	Attempts  int64
}

// UpsertUser creates the account on first login and returns it. An existing
// account keeps its original role, whatever role the new code was issued for.
func (s *Store) UpsertUser(ctx context.Context, phone, role string, createdAt int64) (User, error) {
	const insert = `
		INSERT INTO users (phone, role, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT (phone) DO NOTHING`

	if _, err := s.conn.ExecContext(ctx, insert, phone, role, createdAt); err != nil {
		return User{}, fmt.Errorf("insert user %q: %w", phone, err)
	}

	const query = `SELECT id, phone, role, created_at FROM users WHERE phone = ?`

	var user User
	err := s.conn.QueryRowContext(ctx, query, phone).
		Scan(&user.ID, &user.Phone, &user.Role, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("query user %q: %w", phone, err)
	}

	return user, nil
}

// UserByID returns the account behind an access token.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	const query = `SELECT id, phone, role, created_at FROM users WHERE id = ?`

	var user User
	err := s.conn.QueryRowContext(ctx, query, id).
		Scan(&user.ID, &user.Phone, &user.Role, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("query user %d: %w", id, err)
	}

	return user, nil
}

// CreateOTP stores a new code and kills any unused code of that phone, so only
// the most recent code can be verified.
func (s *Store) CreateOTP(ctx context.Context, phone, code, role string, expiresAt, createdAt int64) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin otp transaction: %w", err)
	}
	defer tx.Rollback()

	const invalidate = `UPDATE otp_codes SET used = 1 WHERE phone = ? AND used = 0`
	if _, err := tx.ExecContext(ctx, invalidate, phone); err != nil {
		return fmt.Errorf("invalidate previous codes for %q: %w", phone, err)
	}

	const insert = `
		INSERT INTO otp_codes (phone, code, role, expires_at, attempts, used, created_at)
		VALUES (?, ?, ?, ?, 0, 0, ?)`
	if _, err := tx.ExecContext(ctx, insert, phone, code, role, expiresAt, createdAt); err != nil {
		return fmt.Errorf("insert otp for %q: %w", phone, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit otp transaction: %w", err)
	}

	return nil
}

// CountOTPsSince counts the codes issued to a phone since the given unix time;
// it backs the per-phone rate limit.
func (s *Store) CountOTPsSince(ctx context.Context, phone string, since int64) (int, error) {
	const query = `SELECT COUNT(*) FROM otp_codes WHERE phone = ? AND created_at >= ?`

	var count int
	if err := s.conn.QueryRowContext(ctx, query, phone, since).Scan(&count); err != nil {
		return 0, fmt.Errorf("count otps for %q: %w", phone, err)
	}

	return count, nil
}

// LatestOTP returns the newest code of a phone that has not been used yet.
func (s *Store) LatestOTP(ctx context.Context, phone string) (OTP, error) {
	const query = `
		SELECT id, phone, code, role, expires_at, attempts
		FROM otp_codes
		WHERE phone = ? AND used = 0
		ORDER BY id DESC
		LIMIT 1`

	var otp OTP
	err := s.conn.QueryRowContext(ctx, query, phone).
		Scan(&otp.ID, &otp.Phone, &otp.Code, &otp.Role, &otp.ExpiresAt, &otp.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return OTP{}, ErrNotFound
	}
	if err != nil {
		return OTP{}, fmt.Errorf("query latest otp for %q: %w", phone, err)
	}

	return otp, nil
}

// RegisterFailedAttempt counts one wrong code and kills the code once the
// attempt budget is spent. It returns the new attempt count.
func (s *Store) RegisterFailedAttempt(ctx context.Context, id, maxAttempts int64) (int64, error) {
	const query = `
		UPDATE otp_codes
		SET attempts = attempts + 1,
			used = CASE WHEN attempts + 1 >= ? THEN 1 ELSE used END
		WHERE id = ?
		RETURNING attempts`

	var attempts int64
	if err := s.conn.QueryRowContext(ctx, query, maxAttempts, id).Scan(&attempts); err != nil {
		return 0, fmt.Errorf("register failed attempt for otp %d: %w", id, err)
	}

	return attempts, nil
}

// MarkOTPUsed burns a code so it can never be verified again.
func (s *Store) MarkOTPUsed(ctx context.Context, id int64) error {
	const query = `UPDATE otp_codes SET used = 1 WHERE id = ?`

	if _, err := s.conn.ExecContext(ctx, query, id); err != nil {
		return fmt.Errorf("mark otp %d used: %w", id, err)
	}

	return nil
}
