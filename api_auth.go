package main

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"strings"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

const (
	// otpCodeDigits matches the four boxes of the login form.
	otpCodeDigits = 4
	// otpTTL matches the 120 second resend countdown of the frontend.
	otpTTL = 2 * time.Minute
	// otpMaxPerPhonePerHour caps how many codes one phone may request.
	otpMaxPerPhonePerHour = 5
	// otpMaxAttempts is how many wrong guesses kill a code.
	otpMaxAttempts = 5
	// tokenTTL is the lifetime of an access token.
	tokenTTL = 7 * 24 * time.Hour
	// passwordResetTTL is how long a password reset token stays valid.
	passwordResetTTL = 15 * time.Minute
	// emailVerifyTTL is how long an email verification token stays valid.
	emailVerifyTTL = 24 * time.Hour

	forgotPasswordGenericMsg = "if an account matching those details exists, password reset instructions have been sent"
)

type sendOTPRequest struct {
	Phone string `json:"phone"`
	Role  string `json:"role"`
}

type sendOTPResponse struct {
	Phone            string `json:"phone"`
	Role             string `json:"role"`
	DevCode          string `json:"dev_code,omitempty"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
}

type verifyOTPRequest struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

// userResponse is the public shape of an account; it never leaks created_at or password_hash.
type userResponse struct {
	ID            int64  `json:"id"`
	Phone         string `json:"phone"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified"`
	HasPassword   bool   `json:"has_password"`
	IsActive      bool   `json:"is_active"`
	Role          string `json:"role"`
}

type authResponse struct {
	Token string       `json:"token"`
	User  userResponse `json:"user"`
}

type passwordLoginRequest struct {
	Identifier string `json:"identifier"`
	Phone      string `json:"phone"`
	Email      string `json:"email"`
	Password   string `json:"password"`
}

type setPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
	Password        string `json:"password"`
}

type forgotPasswordRequest struct {
	Identifier string `json:"identifier"`
	Phone      string `json:"phone"`
	Email      string `json:"email"`
}

type resetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
	Password    string `json:"password"`
}

type sendEmailVerificationRequest struct {
	Email string `json:"email"`
}

type sendEmailVerificationResponse struct {
	Email            string `json:"email"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
	DevToken         string `json:"dev_token,omitempty"`
}

type verifyEmailRequest struct {
	Token string `json:"token"`
}

func newUserResponse(user db.User) userResponse {
	return userResponse{
		ID:            user.ID,
		Phone:         user.Phone,
		Email:         user.Email,
		EmailVerified: user.EmailVerifiedAt != nil,
		HasPassword:   user.PasswordHash != "",
		IsActive:      user.IsActive,
		Role:          user.Role,
	}
}

// handleSendOTP issues a login code for a phone number and account role.
func (s *server) handleSendOTP(w http.ResponseWriter, r *http.Request) {
	var payload sendOTPRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	phone, ok := auth.NormalizePhone(payload.Phone)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid phone number")
		return
	}

	// "supplier" is accepted as an alias of "seller", so the stored role and
	// the token claim are always buyer or seller.
	role := auth.CanonicalRole(strings.TrimSpace(payload.Role))
	if !auth.ValidRole(role) {
		writeError(w, http.StatusBadRequest, "invalid role")
		return
	}

	now := time.Now()
	issued, err := s.store.CountOTPsSince(r.Context(), phone, now.Add(-time.Hour).Unix())
	if err != nil {
		log.Printf("send-otp: count codes for %q: %v", phone, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if issued >= otpMaxPerPhonePerHour {
		writeError(w, http.StatusTooManyRequests, "too many code requests, try again later")
		return
	}

	code, err := randomCode(otpCodeDigits)
	if err != nil {
		log.Printf("send-otp: generate code: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if err := s.store.CreateOTP(r.Context(), phone, code, role, now.Add(otpTTL).Unix(), now.Unix()); err != nil {
		log.Printf("send-otp: store code for %q: %v", phone, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if err := s.sms.SendOTP(r.Context(), phone, code); err != nil {
		log.Printf("send-otp: dispatch sms for %q: %v", phone, err)
		writeError(w, http.StatusBadGateway, "failed to send verification code")
		return
	}

	resp := sendOTPResponse{
		Phone:            phone,
		Role:             role,
		ExpiresInSeconds: int(otpTTL.Seconds()),
	}
	if s.sms.IsDev() {
		resp.DevCode = code
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleVerifyOTP exchanges a valid code for an access token.
func (s *server) handleVerifyOTP(w http.ResponseWriter, r *http.Request) {
	var payload verifyOTPRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	phone, ok := auth.NormalizePhone(payload.Phone)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid phone number")
		return
	}
	code := strings.TrimSpace(payload.Code)

	otp, err := s.store.LatestOTP(r.Context(), phone)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid code")
		return
	}
	if err != nil {
		log.Printf("verify-otp: load latest code for %q: %v", phone, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	now := time.Now().Unix()
	if otp.ExpiresAt <= now {
		if err := s.store.MarkOTPUsed(r.Context(), otp.ID); err != nil {
			log.Printf("verify-otp: expire code %d: %v", otp.ID, err)
		}
		writeError(w, http.StatusGone, "code expired")
		return
	}

	if subtle.ConstantTimeCompare([]byte(otp.Code), []byte(code)) != 1 {
		if _, err := s.store.RegisterFailedAttempt(r.Context(), otp.ID, otpMaxAttempts); err != nil {
			log.Printf("verify-otp: record failed attempt for code %d: %v", otp.ID, err)
		}
		writeError(w, http.StatusUnauthorized, "invalid code")
		return
	}

	if err := s.store.MarkOTPUsed(r.Context(), otp.ID); err != nil {
		log.Printf("verify-otp: consume code %d: %v", otp.ID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	// First login creates the account with the role the code was issued for;
	// later logins keep whatever role the account already has.
	user, err := s.store.UpsertUser(r.Context(), phone, otp.Role, now)
	if err != nil {
		log.Printf("verify-otp: upsert user %q: %v", phone, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if !user.IsActive {
		writeError(w, http.StatusForbidden, "account is suspended")
		return
	}

	s.respondWithAuthToken(w, user, "verify-otp")
}

// handlePasswordLogin authenticates an account by phone or email plus password.
func (s *server) handlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	var payload passwordLoginRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	if payload.Password == "" {
		writeError(w, http.StatusBadRequest, "identifier and password are required")
		return
	}

	rawID := firstNonEmpty(payload.Identifier, payload.Email, payload.Phone)
	if rawID == "" {
		writeError(w, http.StatusBadRequest, "identifier and password are required")
		return
	}

	user, err := s.findUserByLoginInput(r, payload.Identifier, payload.Email, payload.Phone)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("login: lookup user: %v", err)
			writeError(w, http.StatusInternalServerError, "internal server error")
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if !auth.CheckPassword(user.PasswordHash, payload.Password) {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if !user.IsActive {
		writeError(w, http.StatusForbidden, "account is suspended")
		return
	}

	s.respondWithAuthToken(w, user, "login")
}

// handleSetPassword lets an authenticated user set an initial password (e.g.
// after SMS OTP signup) or change an existing password.
func (s *server) handleSetPassword(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	var payload setPasswordRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	user, err := s.store.UserByID(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	if err != nil {
		log.Printf("set-password: load user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if user.PasswordHash != "" && !auth.CheckPassword(user.PasswordHash, payload.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "invalid current password")
		return
	}

	newPassword := payload.NewPassword
	if newPassword == "" {
		newPassword = payload.Password
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := s.store.SetUserPassword(r.Context(), user.ID, hash); err != nil {
		log.Printf("set-password: update user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": "password updated"})
}

// handleForgotPassword initiates a password reset without revealing whether the
// email or phone belongs to an existing account.
func (s *server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var payload forgotPasswordRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	if firstNonEmpty(payload.Identifier, payload.Email, payload.Phone) == "" {
		writeError(w, http.StatusBadRequest, "email or phone is required")
		return
	}

	user, err := s.findUserByLoginInput(r, payload.Identifier, payload.Email, payload.Phone)
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]string{"message": forgotPasswordGenericMsg})
		return
	}
	if err != nil {
		log.Printf("forgot-password: lookup user: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	rawToken, err := auth.GenerateToken()
	if err != nil {
		log.Printf("forgot-password: generate token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	now := time.Now()
	if err := s.store.CreatePasswordResetToken(
		r.Context(),
		user.ID,
		auth.HashToken(rawToken),
		user.Email,
		now.Add(passwordResetTTL).Unix(),
		now.Unix(),
	); err != nil {
		log.Printf("forgot-password: store token for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if user.Email != "" {
		resetLink := fmt.Sprintf("%s/reset-password?token=%s", s.appBaseURL, rawToken)
		body := fmt.Sprintf(
			"Use the following link to reset your OmdeRah password (expires in 15 minutes):\n%s\n\nToken: %s",
			resetLink, rawToken,
		)
		if err := s.email.Send(r.Context(), user.Email, "Reset your OmdeRah password", body); err != nil {
			log.Printf("forgot-password: send email for user %d: %v", user.ID, err)
		}
	} else {
		msg := fmt.Sprintf("OmdeRah password reset token (15m): %s", rawToken)
		if err := s.sms.SendMessage(r.Context(), user.Phone, msg); err != nil {
			log.Printf("forgot-password: send sms for user %d: %v", user.ID, err)
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": forgotPasswordGenericMsg})
}

// handleResetPassword validates a reset token and replaces the user's password.
func (s *server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var payload resetPasswordRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	token := strings.TrimSpace(payload.Token)
	if token == "" {
		writeError(w, http.StatusBadRequest, "token is required")
		return
	}

	newPassword := payload.NewPassword
	if newPassword == "" {
		newPassword = payload.Password
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	err = s.store.ResetPasswordWithToken(r.Context(), auth.HashToken(token), hash, time.Now().Unix())
	switch {
	case errors.Is(err, db.ErrTokenExpired):
		writeError(w, http.StatusGone, "reset token expired")
		return
	case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrTokenUsed):
		writeError(w, http.StatusBadRequest, "invalid or already used reset token")
		return
	case err != nil:
		log.Printf("reset-password: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": "password reset successfully"})
}

// handleSendEmailVerification sets/updates a user's pending email and sends a
// verification link and token.
func (s *server) handleSendEmailVerification(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	var payload sendEmailVerificationRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	user, err := s.store.UserByID(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	if err != nil {
		log.Printf("send-email-verification: load user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	rawEmail := strings.TrimSpace(payload.Email)
	if rawEmail == "" {
		rawEmail = user.Email
	}
	targetEmail, valid := auth.NormalizeEmail(rawEmail)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid email address")
		return
	}

	if user.EmailVerifiedAt != nil && user.Email == targetEmail {
		writeError(w, http.StatusBadRequest, "email is already verified")
		return
	}

	rawToken, err := auth.GenerateToken()
	if err != nil {
		log.Printf("send-email-verification: generate token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	now := time.Now()
	err = s.store.PrepareEmailVerification(
		r.Context(),
		user.ID,
		targetEmail,
		auth.HashToken(rawToken),
		now.Add(emailVerifyTTL).Unix(),
		now.Unix(),
	)
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "email is already in use")
		return
	}
	if err != nil {
		log.Printf("send-email-verification: prepare user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	verifyLink := fmt.Sprintf("%s/verify-email?token=%s", s.appBaseURL, rawToken)
	body := fmt.Sprintf(
		"Verify your email address for OmdeRah by opening:\n%s\n\nVerification token: %s",
		verifyLink, rawToken,
	)
	if err := s.email.Send(r.Context(), targetEmail, "Verify your OmdeRah email", body); err != nil {
		log.Printf("send-email-verification: send email to %q: %v", targetEmail, err)
		writeError(w, http.StatusBadGateway, "failed to send verification email")
		return
	}

	resp := sendEmailVerificationResponse{
		Email:            targetEmail,
		ExpiresInSeconds: int(emailVerifyTTL.Seconds()),
	}
	if s.email.IsDev() {
		resp.DevToken = rawToken
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleVerifyEmail consumes an email verification token and marks the email verified.
func (s *server) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var payload verifyEmailRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	token := strings.TrimSpace(payload.Token)
	if token == "" {
		writeError(w, http.StatusBadRequest, "token is required")
		return
	}

	user, err := s.store.VerifyEmailWithToken(r.Context(), auth.HashToken(token), time.Now().Unix())
	switch {
	case errors.Is(err, db.ErrTokenExpired):
		writeError(w, http.StatusGone, "verification token expired")
		return
	case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrTokenUsed):
		writeError(w, http.StatusBadRequest, "invalid verification token")
		return
	case errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, "email is already in use")
		return
	case err != nil:
		log.Printf("verify-email: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"message": "email verified",
		"user":    newUserResponse(user),
	})
}

func (s *server) respondWithAuthToken(w http.ResponseWriter, user db.User, action string) {
	token, err := s.tokens.Issue(user.ID, user.Phone, user.Role, time.Now())
	if err != nil {
		log.Printf("%s: issue token for user %d: %v", action, user.ID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	writeJSON(w, http.StatusOK, authResponse{Token: token, User: newUserResponse(user)})
}

func (s *server) findUserByLoginInput(r *http.Request, identifier, emailInput, phoneInput string) (db.User, error) {
	if strings.TrimSpace(emailInput) != "" {
		emailAddr, ok := auth.NormalizeEmail(emailInput)
		if !ok {
			return db.User{}, db.ErrNotFound
		}
		return s.store.UserByEmail(r.Context(), emailAddr)
	}
	if strings.TrimSpace(phoneInput) != "" {
		phone, ok := auth.NormalizePhone(phoneInput)
		if !ok {
			return db.User{}, db.ErrNotFound
		}
		return s.store.UserByPhone(r.Context(), phone)
	}

	trimmed := strings.TrimSpace(identifier)
	if emailAddr, ok := auth.NormalizeEmail(trimmed); ok {
		return s.store.UserByEmail(r.Context(), emailAddr)
	}
	if phone, ok := auth.NormalizePhone(trimmed); ok {
		return s.store.UserByPhone(r.Context(), phone)
	}
	return db.User{}, db.ErrNotFound
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// handleMe returns the account behind the bearer token.
func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	user, err := s.store.UserByID(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	if err != nil {
		log.Printf("auth/me: load user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	writeJSON(w, http.StatusOK, newUserResponse(user))
}

// randomCode builds a numeric code of the given length from crypto/rand.
func randomCode(digits int) (string, error) {
	limit := int64(1)
	for range digits {
		limit *= 10
	}

	value, err := rand.Int(rand.Reader, big.NewInt(limit))
	if err != nil {
		return "", fmt.Errorf("generate random code: %w", err)
	}

	return fmt.Sprintf("%0*d", digits, value.Int64()), nil
}
