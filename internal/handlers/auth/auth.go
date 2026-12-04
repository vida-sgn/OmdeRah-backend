package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strings"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

// Handler serves the auth HTTP endpoints.
type Handler struct {
	*common.Server
}

// New constructs a auth Handler.
func New(s *common.Server) *Handler {
	return &Handler{Server: s}
}

const (
	// OtpCodeDigits matches the four boxes of the login form.
	OtpCodeDigits = 4
	// OtpTTL matches the 120 second resend countdown of the frontend.
	OtpTTL = 2 * time.Minute
	// OtpMaxPerPhonePerHour caps how many codes one phone may request.
	OtpMaxPerPhonePerHour = 5
	// OtpMaxAttempts is how many wrong guesses kill a code.
	OtpMaxAttempts = 5
	// TokenTTL is the lifetime of an access token.
	TokenTTL = 7 * 24 * time.Hour
	// passwordResetTTL is how long a password reset token stays valid.
	passwordResetTTL = 15 * time.Minute
	// emailVerifyTTL is how long an email verification token stays valid.
	emailVerifyTTL = 24 * time.Hour

	forgotPasswordGenericMsg = "if an account matching those details exists, password reset instructions have been sent"
)

type SendOTPRequest struct {
	Phone string `json:"phone"`
	Role  string `json:"role"`
}

type SendOTPResponse struct {
	Phone            string `json:"phone"`
	Role             string `json:"role"`
	DevCode          string `json:"dev_code,omitempty"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
}

type VerifyOTPRequest struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

// UserResponse is the public shape of an account; it never leaks created_at or password_hash.
type UserResponse struct {
	ID            int64  `json:"id"`
	Phone         string `json:"phone"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified"`
	HasPassword   bool   `json:"has_password"`
	IsActive      bool   `json:"is_active"`
	Role          string `json:"role"`
}

type AuthResponse struct {
	Token string       `json:"token"`
	User  UserResponse `json:"user"`
}

type PasswordLoginRequest struct {
	Identifier string `json:"identifier"`
	Phone      string `json:"phone"`
	Email      string `json:"email"`
	Password   string `json:"password"`
}

type SetPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
	Password        string `json:"password"`
}

type ForgotPasswordRequest struct {
	Identifier string `json:"identifier"`
	Phone      string `json:"phone"`
	Email      string `json:"email"`
}

type ResetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
	Password    string `json:"password"`
}

type SendEmailVerificationRequest struct {
	Email string `json:"email"`
}

type SendEmailVerificationResponse struct {
	Email            string `json:"email"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
	DevToken         string `json:"dev_token,omitempty"`
}

type VerifyEmailRequest struct {
	Token string `json:"token"`
}

func NewUserResponse(user db.User) UserResponse {
	return UserResponse{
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
func (h *Handler) HandleSendOTP(w http.ResponseWriter, r *http.Request) {
	var payload SendOTPRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	phone, ok := auth.NormalizePhone(payload.Phone)
	if !ok {
		common.WriteError(w, http.StatusBadRequest, "invalid phone number")
		return
	}

	// "supplier" is accepted as an alias of "seller", so the stored role and
	// the token claim are always buyer or seller.
	role := auth.CanonicalRole(strings.TrimSpace(payload.Role))
	if !auth.ValidRole(role) {
		common.WriteError(w, http.StatusBadRequest, "invalid role")
		return
	}

	now := time.Now()
	issued, err := h.Store.CountOTPsSince(r.Context(), phone, now.Add(-time.Hour).Unix())
	if err != nil {
		log.Printf("send-otp: count codes for %q: %v", phone, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if issued >= OtpMaxPerPhonePerHour {
		common.WriteError(w, http.StatusTooManyRequests, "too many code requests, try again later")
		return
	}

	code, err := randomCode(OtpCodeDigits)
	if err != nil {
		log.Printf("send-otp: generate code: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if err := h.Store.CreateOTP(r.Context(), phone, code, role, now.Add(OtpTTL).Unix(), now.Unix()); err != nil {
		log.Printf("send-otp: store code for %q: %v", phone, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if err := h.SMS.SendOTP(r.Context(), phone, code); err != nil {
		log.Printf("send-otp: dispatch sms for %q: %v", phone, err)
		common.WriteError(w, http.StatusBadGateway, "failed to send verification code")
		return
	}

	resp := SendOTPResponse{
		Phone:            phone,
		Role:             role,
		ExpiresInSeconds: int(OtpTTL.Seconds()),
	}
	if h.SMS.IsDev() {
		resp.DevCode = code
	}

	common.WriteJSON(w, http.StatusOK, resp)
}

// handleVerifyOTP exchanges a valid code for an access token.
func (h *Handler) HandleVerifyOTP(w http.ResponseWriter, r *http.Request) {
	var payload VerifyOTPRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	phone, ok := auth.NormalizePhone(payload.Phone)
	if !ok {
		common.WriteError(w, http.StatusBadRequest, "invalid phone number")
		return
	}
	code := strings.TrimSpace(payload.Code)

	otp, err := h.Store.LatestOTP(r.Context(), phone)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusUnauthorized, "invalid code")
		return
	}
	if err != nil {
		log.Printf("verify-otp: load latest code for %q: %v", phone, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	now := time.Now().Unix()
	if otp.ExpiresAt <= now {
		if err := h.Store.MarkOTPUsed(r.Context(), otp.ID); err != nil {
			log.Printf("verify-otp: expire code %d: %v", otp.ID, err)
		}
		common.WriteError(w, http.StatusGone, "code expired")
		return
	}

	if subtle.ConstantTimeCompare([]byte(otp.Code), []byte(code)) != 1 {
		if _, err := h.Store.RegisterFailedAttempt(r.Context(), otp.ID, OtpMaxAttempts); err != nil {
			log.Printf("verify-otp: record failed attempt for code %d: %v", otp.ID, err)
		}
		common.WriteError(w, http.StatusUnauthorized, "invalid code")
		return
	}

	if err := h.Store.MarkOTPUsed(r.Context(), otp.ID); err != nil {
		log.Printf("verify-otp: consume code %d: %v", otp.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	// First login creates the account with the role the code was issued for;
	// later logins keep whatever role the account already has.
	user, err := h.Store.UpsertUser(r.Context(), phone, otp.Role, now)
	if err != nil {
		log.Printf("verify-otp: upsert user %q: %v", phone, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if !user.IsActive {
		common.WriteError(w, http.StatusForbidden, "account is suspended")
		return
	}

	h.respondWithAuthToken(w, user, "verify-otp")
}

// handlePasswordLogin authenticates an account by phone or email plus password.
func (h *Handler) HandlePasswordLogin(w http.ResponseWriter, r *http.Request) {
	var payload PasswordLoginRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	if payload.Password == "" {
		common.WriteError(w, http.StatusBadRequest, "identifier and password are required")
		return
	}

	rawID := firstNonEmpty(payload.Identifier, payload.Email, payload.Phone)
	if rawID == "" {
		common.WriteError(w, http.StatusBadRequest, "identifier and password are required")
		return
	}

	user, err := h.findUserByLoginInput(r, payload.Identifier, payload.Email, payload.Phone)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("login: lookup user: %v", err)
			common.WriteError(w, http.StatusInternalServerError, "internal server error")
			return
		}
		common.WriteError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if !auth.CheckPassword(user.PasswordHash, payload.Password) {
		common.WriteError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if !user.IsActive {
		common.WriteError(w, http.StatusForbidden, "account is suspended")
		return
	}

	h.respondWithAuthToken(w, user, "login")
}

// handleSetPassword lets an authenticated user set an initial password (e.g.
// after SMS OTP signup) or change an existing password.
func (h *Handler) HandleSetPassword(w http.ResponseWriter, r *http.Request) {
	claims, ok := common.ClaimsFrom(r.Context())
	if !ok {
		common.WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	var payload SetPasswordRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	user, err := h.Store.UserByID(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	if err != nil {
		log.Printf("set-password: load user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if user.PasswordHash != "" && !auth.CheckPassword(user.PasswordHash, payload.CurrentPassword) {
		common.WriteError(w, http.StatusUnauthorized, "invalid current password")
		return
	}

	newPassword := payload.NewPassword
	if newPassword == "" {
		newPassword = payload.Password
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		common.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.Store.SetUserPassword(r.Context(), user.ID, hash); err != nil {
		log.Printf("set-password: update user %d: %v", user.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	common.WriteJSON(w, http.StatusOK, map[string]string{"message": "password updated"})
}

// handleForgotPassword initiates a password reset without revealing whether the
// email or phone belongs to an existing account.
func (h *Handler) HandleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var payload ForgotPasswordRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	if firstNonEmpty(payload.Identifier, payload.Email, payload.Phone) == "" {
		common.WriteError(w, http.StatusBadRequest, "email or phone is required")
		return
	}

	user, err := h.findUserByLoginInput(r, payload.Identifier, payload.Email, payload.Phone)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteJSON(w, http.StatusOK, map[string]string{"message": forgotPasswordGenericMsg})
		return
	}
	if err != nil {
		log.Printf("forgot-password: lookup user: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	rawToken, err := auth.GenerateToken()
	if err != nil {
		log.Printf("forgot-password: generate token: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	now := time.Now()
	if err := h.Store.CreatePasswordResetToken(
		r.Context(),
		user.ID,
		auth.HashToken(rawToken),
		user.Email,
		now.Add(passwordResetTTL).Unix(),
		now.Unix(),
	); err != nil {
		log.Printf("forgot-password: store token for user %d: %v", user.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	if user.Email != "" {
		resetLink := fmt.Sprintf("%s/reset-password?token=%s", h.AppBaseURL, rawToken)
		body := fmt.Sprintf(
			"Use the following link to reset your OmdeRah password (expires in 15 minutes):\n%s\n\nToken: %s",
			resetLink, rawToken,
		)
		if err := h.Email.Send(r.Context(), user.Email, "Reset your OmdeRah password", body); err != nil {
			log.Printf("forgot-password: send email for user %d: %v", user.ID, err)
		}
	} else {
		msg := fmt.Sprintf("OmdeRah password reset token (15m): %s", rawToken)
		if err := h.SMS.SendMessage(r.Context(), user.Phone, msg); err != nil {
			log.Printf("forgot-password: send sms for user %d: %v", user.ID, err)
		}
	}

	common.WriteJSON(w, http.StatusOK, map[string]string{"message": forgotPasswordGenericMsg})
}

// handleResetPassword validates a reset token and replaces the user's password.
func (h *Handler) HandleResetPassword(w http.ResponseWriter, r *http.Request) {
	var payload ResetPasswordRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	token := strings.TrimSpace(payload.Token)
	if token == "" {
		common.WriteError(w, http.StatusBadRequest, "token is required")
		return
	}

	newPassword := payload.NewPassword
	if newPassword == "" {
		newPassword = payload.Password
	}

	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		common.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	err = h.Store.ResetPasswordWithToken(r.Context(), auth.HashToken(token), hash, time.Now().Unix())
	switch {
	case errors.Is(err, db.ErrTokenExpired):
		common.WriteError(w, http.StatusGone, "reset token expired")
		return
	case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrTokenUsed):
		common.WriteError(w, http.StatusBadRequest, "invalid or already used reset token")
		return
	case err != nil:
		log.Printf("reset-password: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	common.WriteJSON(w, http.StatusOK, map[string]string{"message": "password reset successfully"})
}

// handleSendEmailVerification sets/updates a user's pending email and sends a
// verification link and token.
func (h *Handler) HandleSendEmailVerification(w http.ResponseWriter, r *http.Request) {
	claims, ok := common.ClaimsFrom(r.Context())
	if !ok {
		common.WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	var payload SendEmailVerificationRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	user, err := h.Store.UserByID(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	if err != nil {
		log.Printf("send-email-verification: load user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	rawEmail := strings.TrimSpace(payload.Email)
	if rawEmail == "" {
		rawEmail = user.Email
	}
	targetEmail, valid := auth.NormalizeEmail(rawEmail)
	if !valid {
		common.WriteError(w, http.StatusBadRequest, "invalid email address")
		return
	}

	if user.EmailVerifiedAt != nil && user.Email == targetEmail {
		common.WriteError(w, http.StatusBadRequest, "email is already verified")
		return
	}

	rawToken, err := auth.GenerateToken()
	if err != nil {
		log.Printf("send-email-verification: generate token: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	now := time.Now()
	err = h.Store.PrepareEmailVerification(
		r.Context(),
		user.ID,
		targetEmail,
		auth.HashToken(rawToken),
		now.Add(emailVerifyTTL).Unix(),
		now.Unix(),
	)
	if errors.Is(err, db.ErrConflict) {
		common.WriteError(w, http.StatusConflict, "email is already in use")
		return
	}
	if err != nil {
		log.Printf("send-email-verification: prepare user %d: %v", user.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	verifyLink := fmt.Sprintf("%s/verify-email?token=%s", h.AppBaseURL, rawToken)
	body := fmt.Sprintf(
		"Verify your email address for OmdeRah by opening:\n%s\n\nVerification token: %s",
		verifyLink, rawToken,
	)
	if err := h.Email.Send(r.Context(), targetEmail, "Verify your OmdeRah email", body); err != nil {
		log.Printf("send-email-verification: send email to %q: %v", targetEmail, err)
		common.WriteError(w, http.StatusBadGateway, "failed to send verification email")
		return
	}

	resp := SendEmailVerificationResponse{
		Email:            targetEmail,
		ExpiresInSeconds: int(emailVerifyTTL.Seconds()),
	}
	if h.Email.IsDev() {
		resp.DevToken = rawToken
	}

	common.WriteJSON(w, http.StatusOK, resp)
}

// handleVerifyEmail consumes an email verification token and marks the email verified.
func (h *Handler) HandleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var payload VerifyEmailRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	token := strings.TrimSpace(payload.Token)
	if token == "" {
		common.WriteError(w, http.StatusBadRequest, "token is required")
		return
	}

	user, err := h.Store.VerifyEmailWithToken(r.Context(), auth.HashToken(token), time.Now().Unix())
	switch {
	case errors.Is(err, db.ErrTokenExpired):
		common.WriteError(w, http.StatusGone, "verification token expired")
		return
	case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrTokenUsed):
		common.WriteError(w, http.StatusBadRequest, "invalid verification token")
		return
	case errors.Is(err, db.ErrConflict):
		common.WriteError(w, http.StatusConflict, "email is already in use")
		return
	case err != nil:
		log.Printf("verify-email: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	common.WriteJSON(w, http.StatusOK, map[string]any{
		"message": "email verified",
		"user":    NewUserResponse(user),
	})
}

func (h *Handler) respondWithAuthToken(w http.ResponseWriter, user db.User, action string) {
	token, err := h.Tokens.Issue(user.ID, user.Phone, user.Role, time.Now())
	if err != nil {
		log.Printf("%s: issue token for user %d: %v", action, user.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	common.WriteJSON(w, http.StatusOK, AuthResponse{Token: token, User: NewUserResponse(user)})
}

func (h *Handler) findUserByLoginInput(r *http.Request, identifier, emailInput, phoneInput string) (db.User, error) {
	if strings.TrimSpace(emailInput) != "" {
		emailAddr, ok := auth.NormalizeEmail(emailInput)
		if !ok {
			return db.User{}, db.ErrNotFound
		}
		return h.Store.UserByEmail(r.Context(), emailAddr)
	}
	if strings.TrimSpace(phoneInput) != "" {
		phone, ok := auth.NormalizePhone(phoneInput)
		if !ok {
			return db.User{}, db.ErrNotFound
		}
		return h.Store.UserByPhone(r.Context(), phone)
	}

	trimmed := strings.TrimSpace(identifier)
	if emailAddr, ok := auth.NormalizeEmail(trimmed); ok {
		return h.Store.UserByEmail(r.Context(), emailAddr)
	}
	if phone, ok := auth.NormalizePhone(trimmed); ok {
		return h.Store.UserByPhone(r.Context(), phone)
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
func (h *Handler) HandleMe(w http.ResponseWriter, r *http.Request) {
	claims, ok := common.ClaimsFrom(r.Context())
	if !ok {
		common.WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	user, err := h.Store.UserByID(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	if err != nil {
		log.Printf("auth/me: load user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	common.WriteJSON(w, http.StatusOK, NewUserResponse(user))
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
