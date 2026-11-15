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
)

type sendOTPRequest struct {
	Phone string `json:"phone"`
	Role  string `json:"role"`
}

type sendOTPResponse struct {
	Phone            string `json:"phone"`
	Role             string `json:"role"`
	DevCode          string `json:"dev_code"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
}

type verifyOTPRequest struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

// userResponse is the public shape of an account; it never leaks created_at.
type userResponse struct {
	ID    int64  `json:"id"`
	Phone string `json:"phone"`
	Role  string `json:"role"`
}

type authResponse struct {
	Token string       `json:"token"`
	User  userResponse `json:"user"`
}

func newUserResponse(user db.User) userResponse {
	return userResponse{ID: user.ID, Phone: user.Phone, Role: user.Role}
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

	// Dev only: no SMS provider is wired yet, so the code travels back in the
	// response. Drop dev_code once SMS delivery exists.
	writeJSON(w, http.StatusOK, sendOTPResponse{
		Phone:            phone,
		Role:             role,
		DevCode:          code,
		ExpiresInSeconds: int(otpTTL.Seconds()),
	})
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

	token, err := s.tokens.Issue(user.ID, user.Phone, user.Role, time.Now())
	if err != nil {
		log.Printf("verify-otp: issue token for user %d: %v", user.ID, err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	writeJSON(w, http.StatusOK, authResponse{Token: token, User: newUserResponse(user)})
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
