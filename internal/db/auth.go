package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	// TokenPurposeEmailVerify identifies email verification tokens in auth_tokens.
	TokenPurposeEmailVerify = "email_verify"
	// TokenPurposePasswordReset identifies password reset tokens in auth_tokens.
	TokenPurposePasswordReset = "password_reset"
)

var (
	// ErrConflict is returned when an operation violates a uniqueness rule (e.g. email already used).
	ErrConflict = errors.New("conflict")
	// ErrTokenExpired is returned when a verification or reset token has expired.
	ErrTokenExpired = errors.New("token expired")
	// ErrTokenUsed is returned when a verification or reset token has already been consumed.
	ErrTokenUsed = errors.New("token already used")
)

// User is a marketplace account identified by its phone number and optional email.
// Timestamps are unix seconds, like the rest of the schema.
type User struct {
	ID              int64
	Phone           string
	Email           string
	PasswordHash    string
	EmailVerifiedAt *int64
	Role            string
	IsActive        bool
	CreatedAt       int64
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

const userColumns = `id, phone, email, password_hash, email_verified_at, role, is_active, created_at`

func scanUser(scanner interface{ Scan(...any) error }) (User, error) {
	var (
		user       User
		verifiedAt sql.NullInt64
	)

	err := scanner.Scan(
		&user.ID,
		&user.Phone,
		&user.Email,
		&user.PasswordHash,
		&verifiedAt,
		&user.Role,
		&user.IsActive,
		&user.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	if verifiedAt.Valid {
		v := verifiedAt.Int64
		user.EmailVerifiedAt = &v
	}
	return user, nil
}

// UpsertUser creates the account on first login and returns it. An existing
// account keeps its original role, whatever role the new code was issued for.
func (s *Store) UpsertUser(ctx context.Context, phone, role string, createdAt int64) (User, error) {
	const insert = `
		INSERT INTO users (phone, role, is_active, created_at)
		VALUES (?, ?, 1, ?)
		ON CONFLICT (phone) DO NOTHING`

	if _, err := s.conn.ExecContext(ctx, insert, phone, role, createdAt); err != nil {
		return User{}, fmt.Errorf("insert user %q: %w", phone, err)
	}

	return s.UserByPhone(ctx, phone)
}

// EnsureAdminUser creates or updates an active admin account for phone with the
// given password hash.
func (s *Store) EnsureAdminUser(ctx context.Context, phone, passwordHash string, createdAt int64) (User, error) {
	const insert = `
		INSERT INTO users (phone, password_hash, role, is_active, created_at)
		VALUES (?, ?, 'admin', 1, ?)
		ON CONFLICT (phone) DO UPDATE SET
			password_hash = excluded.password_hash,
			role = 'admin',
			is_active = 1`

	if _, err := s.conn.ExecContext(ctx, insert, phone, passwordHash, createdAt); err != nil {
		return User{}, fmt.Errorf("seed admin %q: %w", phone, err)
	}

	return s.UserByPhone(ctx, phone)
}

// UserByID returns the account behind an access token.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return s.queryUser(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id)
}

// UserByPhone returns the account matching a normalized phone number.
func (s *Store) UserByPhone(ctx context.Context, phone string) (User, error) {
	return s.queryUser(ctx, `SELECT `+userColumns+` FROM users WHERE phone = ?`, phone)
}

// UserByEmail returns the account matching a normalized email address.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	if email == "" {
		return User{}, ErrNotFound
	}
	return s.queryUser(ctx, `SELECT `+userColumns+` FROM users WHERE email = ?`, email)
}

func (s *Store) queryUser(ctx context.Context, query string, arg any) (User, error) {
	user, err := scanUser(s.conn.QueryRowContext(ctx, query, arg))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return User{}, ErrNotFound
		}
		return User{}, fmt.Errorf("query user: %w", err)
	}
	return user, nil
}

// SetUserPassword updates a user's bcrypt password hash.
func (s *Store) SetUserPassword(ctx context.Context, userID int64, passwordHash string) error {
	res, err := s.conn.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID)
	if err != nil {
		return fmt.Errorf("set password for user %d: %w", userID, err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected for user %d: %w", userID, err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// PrepareEmailVerification assigns the pending email to userID (clearing
// email_verified_at if the address changed), invalidates prior verification
// tokens, and stores the new hashed token.
func (s *Store) PrepareEmailVerification(ctx context.Context, userID int64, email, tokenHash string, expiresAt, now int64) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin email verification tx: %w", err)
	}
	defer tx.Rollback()

	var ownerID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE email = ? AND id <> ?`, email, userID).Scan(&ownerID)
	if err == nil {
		return ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check email uniqueness: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET email_verified_at = CASE WHEN email = ? THEN email_verified_at ELSE NULL END,
			email = ?
		WHERE id = ?`, email, email, userID); err != nil {
		return fmt.Errorf("update user pending email: %w", err)
	}

	if err := insertAuthToken(ctx, tx, userID, tokenHash, TokenPurposeEmailVerify, email, expiresAt, now); err != nil {
		return err
	}

	return tx.Commit()
}

// CreatePasswordResetToken invalidates prior reset tokens for userID and stores a new one.
func (s *Store) CreatePasswordResetToken(ctx context.Context, userID int64, tokenHash, targetEmail string, expiresAt, now int64) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin password reset tx: %w", err)
	}
	defer tx.Rollback()

	if err := insertAuthToken(ctx, tx, userID, tokenHash, TokenPurposePasswordReset, targetEmail, expiresAt, now); err != nil {
		return err
	}

	return tx.Commit()
}

func insertAuthToken(ctx context.Context, tx *sql.Tx, userID int64, tokenHash, purpose, targetEmail string, expiresAt, now int64) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE auth_tokens SET used_at = ? WHERE user_id = ? AND purpose = ? AND used_at IS NULL`,
		now, userID, purpose,
	); err != nil {
		return fmt.Errorf("invalidate prior %s tokens: %w", purpose, err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO auth_tokens (user_id, token_hash, purpose, target_email, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		userID, tokenHash, purpose, targetEmail, expiresAt, now,
	); err != nil {
		return fmt.Errorf("insert %s token: %w", purpose, err)
	}
	return nil
}

type consumedToken struct {
	ID          int64
	UserID      int64
	TargetEmail string
}

func consumeAuthTokenTx(ctx context.Context, tx *sql.Tx, tokenHash, purpose string, now int64) (consumedToken, error) {
	var (
		tok    consumedToken
		exp    int64
		usedAt sql.NullInt64
	)
	err := tx.QueryRowContext(ctx,
		`SELECT id, user_id, target_email, expires_at, used_at
		 FROM auth_tokens
		 WHERE token_hash = ? AND purpose = ?`,
		tokenHash, purpose,
	).Scan(&tok.ID, &tok.UserID, &tok.TargetEmail, &exp, &usedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return consumedToken{}, ErrNotFound
	}
	if err != nil {
		return consumedToken{}, fmt.Errorf("lookup %s token: %w", purpose, err)
	}

	if usedAt.Valid {
		return consumedToken{}, ErrTokenUsed
	}
	if exp <= now {
		return consumedToken{}, ErrTokenExpired
	}

	res, err := tx.ExecContext(ctx,
		`UPDATE auth_tokens SET used_at = ? WHERE id = ? AND used_at IS NULL`,
		now, tok.ID,
	)
	if err != nil {
		return consumedToken{}, fmt.Errorf("consume %s token: %w", purpose, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return consumedToken{}, fmt.Errorf("consume %s token rows: %w", purpose, err)
	}
	if affected == 0 {
		return consumedToken{}, ErrTokenUsed
	}

	return tok, nil
}

// VerifyEmailWithToken validates and consumes an email_verify token and marks
// the user's email as verified.
func (s *Store) VerifyEmailWithToken(ctx context.Context, tokenHash string, now int64) (User, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin verify email tx: %w", err)
	}
	defer tx.Rollback()

	tok, err := consumeAuthTokenTx(ctx, tx, tokenHash, TokenPurposeEmailVerify, now)
	if err != nil {
		return User{}, err
	}

	var conflictID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE email = ? AND id <> ?`, tok.TargetEmail, tok.UserID).Scan(&conflictID)
	if err == nil {
		return User{}, ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("check email conflict: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET email = ?, email_verified_at = ? WHERE id = ?`,
		tok.TargetEmail, now, tok.UserID,
	); err != nil {
		return User{}, fmt.Errorf("mark email verified: %w", err)
	}

	user, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, tok.UserID))
	if err != nil {
		return User{}, fmt.Errorf("reload verified user: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit verify email tx: %w", err)
	}
	return user, nil
}

// ResetPasswordWithToken validates and consumes a password_reset token and
// updates the user's password hash.
func (s *Store) ResetPasswordWithToken(ctx context.Context, tokenHash, passwordHash string, now int64) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reset password tx: %w", err)
	}
	defer tx.Rollback()

	tok, err := consumeAuthTokenTx(ctx, tx, tokenHash, TokenPurposePasswordReset, now)
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ? WHERE id = ?`,
		passwordHash, tok.UserID,
	); err != nil {
		return fmt.Errorf("update password hash: %w", err)
	}

	return tx.Commit()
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
