package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"omderah-backend/internal/auth"
)

// TestSendOTPNormalizesPhone covers the folding the login form relies on: every
// non-digit is dropped and Persian/Arabic-Indic digits become ASCII.
func TestSendOTPNormalizesPhone(t *testing.T) {
	ts := newTestServer(t)

	cases := []struct {
		name  string
		phone string
	}{
		{"ascii", "09123456789"},
		{"persian digits", "۰۹۱۲۳۴۵۶۷۸۹"},
		{"arabic-indic digits", "٠٩١٢٣٤٥٦٧٨٩"},
		{"separators", "0912-345-6789"},
		{"leading zeros", "0009123456789"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// Every case folds onto the same phone, so the codes share the
			// hourly budget of that number; four codes stay below the limit.
			res := ts.do(http.MethodPost, "/api/auth/send-otp", "",
				sendOTPRequest{Phone: testCase.phone, Role: auth.RoleBuyer}).
				requireStatus(t, http.StatusOK)

			var otp sendOTPResponse
			res.decode(t, &otp)

			requireEqual(t, "normalised phone", otp.Phone, "9123456789")
			requireEqual(t, "role", otp.Role, auth.RoleBuyer)
			requireEqual(t, "dev_code length", len(otp.DevCode), otpCodeDigits)
			requireEqual(t, "expires_in_seconds", otp.ExpiresInSeconds, int(otpTTL.Seconds()))

			if _, err := strconv.Atoi(otp.DevCode); err != nil {
				t.Errorf("dev_code %q is not numeric: %v", otp.DevCode, err)
			}
		})
	}
}

// TestSendOTPRejectsInvalidInput covers the two 400 cases of the issue route.
func TestSendOTPRejectsInvalidInput(t *testing.T) {
	ts := newTestServer(t)

	res := ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: "12345", Role: auth.RoleBuyer}).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid phone number")

	res = ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: "09123456789", Role: "admin"}).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid role")

	// The login form's "supplier" tab is an alias of seller, never a stored
	// role of its own.
	res = ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: "09123456789", Role: auth.RoleSupplier}).
		requireStatus(t, http.StatusOK)

	var otp sendOTPResponse
	res.decode(t, &otp)
	requireEqual(t, "role", otp.Role, auth.RoleSeller)
}

// TestVerifyOTPWrongCode covers the 401 of a wrong guess: the code survives the
// first misses and still verifies afterwards.
func TestVerifyOTPWrongCode(t *testing.T) {
	ts := newTestServer(t)

	sent := ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: "09123456789", Role: auth.RoleBuyer}).
		requireStatus(t, http.StatusOK)

	var otp sendOTPResponse
	sent.decode(t, &otp)

	res := ts.do(http.MethodPost, "/api/auth/verify-otp", "",
		verifyOTPRequest{Phone: "09123456789", Code: wrongCode(otp.DevCode)}).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "invalid code")

	ts.do(http.MethodPost, "/api/auth/verify-otp", "",
		verifyOTPRequest{Phone: "09123456789", Code: otp.DevCode}).
		requireStatus(t, http.StatusOK)
}

// TestVerifyOTPExpiredCode covers the 410 of a code that outlived its window.
// The code is written through the store, because no route can age one.
func TestVerifyOTPExpiredCode(t *testing.T) {
	ts := newTestServer(t)

	past := time.Now().Add(-otpTTL - time.Minute).Unix()
	if err := ts.server.store.CreateOTP(context.Background(), "9123456789", "1234", auth.RoleBuyer, past, past); err != nil {
		t.Fatalf("store expired code: %v", err)
	}

	res := ts.do(http.MethodPost, "/api/auth/verify-otp", "",
		verifyOTPRequest{Phone: "09123456789", Code: "1234"}).
		requireStatus(t, http.StatusGone)
	requireEqual(t, "error", res.errorMessage(t), "code expired")
}

// TestVerifyOTPFifthWrongGuessKillsCode covers the attempt budget: after five
// misses even the right code is refused.
func TestVerifyOTPFifthWrongGuessKillsCode(t *testing.T) {
	ts := newTestServer(t)

	sent := ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: "09123456789", Role: auth.RoleBuyer}).
		requireStatus(t, http.StatusOK)

	var otp sendOTPResponse
	sent.decode(t, &otp)

	for attempt := 1; attempt <= otpMaxAttempts; attempt++ {
		ts.do(http.MethodPost, "/api/auth/verify-otp", "",
			verifyOTPRequest{Phone: "09123456789", Code: wrongCode(otp.DevCode)}).
			requireStatus(t, http.StatusUnauthorized)
	}

	res := ts.do(http.MethodPost, "/api/auth/verify-otp", "",
		verifyOTPRequest{Phone: "09123456789", Code: otp.DevCode}).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "invalid code")
}

// TestSendOTPResendInvalidatesOlderCode covers the resend rule: only the newest
// code of a phone verifies.
func TestSendOTPResendInvalidatesOlderCode(t *testing.T) {
	ts := newTestServer(t)

	first := ts.requestCode(t, "09123456789")

	// The code is random, so a resend may repeat it; ask again until the two
	// differ (at most five codes per phone and hour).
	second := first
	for attempt := 0; second == first && attempt < otpMaxPerPhonePerHour-1; attempt++ {
		second = ts.requestCode(t, "09123456789")
	}
	if second == first {
		t.Fatalf("two resends produced the same code %q", first)
	}

	ts.do(http.MethodPost, "/api/auth/verify-otp", "",
		verifyOTPRequest{Phone: "09123456789", Code: first}).
		requireStatus(t, http.StatusUnauthorized)

	ts.do(http.MethodPost, "/api/auth/verify-otp", "",
		verifyOTPRequest{Phone: "09123456789", Code: second}).
		requireStatus(t, http.StatusOK)
}

// TestSendOTPRateLimit covers the hourly budget of one phone.
func TestSendOTPRateLimit(t *testing.T) {
	ts := newTestServer(t)

	for issued := 0; issued < otpMaxPerPhonePerHour; issued++ {
		ts.requestCode(t, "09123456789")
	}

	res := ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: "09123456789", Role: auth.RoleBuyer}).
		requireStatus(t, http.StatusTooManyRequests)
	requireEqual(t, "error", res.errorMessage(t), "too many code requests, try again later")
}

// TestFirstLoginCreatesRoleAndLaterLoginsKeepIt covers the account rule: the
// first code decides the role, later codes never change it.
func TestFirstLoginCreatesRoleAndLaterLoginsKeepIt(t *testing.T) {
	ts := newTestServer(t)

	seller := ts.login("09131234567", auth.RoleSupplier)
	requireEqual(t, "role of the new account", seller.user.Role, auth.RoleSeller)
	requireEqual(t, "stored phone", seller.user.Phone, "9131234567")

	// The same phone now asks for a buyer code: the account stays a seller.
	buyer := ts.login("09131234567", auth.RoleBuyer)
	requireEqual(t, "role after the second login", buyer.user.Role, auth.RoleSeller)
	requireEqual(t, "account id", buyer.user.ID, seller.user.ID)

	var me userResponse
	ts.do(http.MethodGet, "/api/auth/me", buyer.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &me)
	requireEqual(t, "role of /me", me.Role, auth.RoleSeller)
}

// TestTokenClaims covers the JWT payload the guards read.
func TestTokenClaims(t *testing.T) {
	ts := newTestServer(t)

	buyer := ts.freshBuyer()

	parts := strings.Split(buyer.token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d segments, want 3", len(parts))
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode token payload: %v", err)
	}

	var claims struct {
		UserID    int64  `json:"user_id"`
		Phone     string `json:"phone"`
		Role      string `json:"role"`
		Subject   string `json:"sub"`
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("decode token claims: %v", err)
	}

	requireEqual(t, "user_id", claims.UserID, buyer.user.ID)
	requireEqual(t, "phone", claims.Phone, buyer.user.Phone)
	requireEqual(t, "role", claims.Role, auth.RoleBuyer)
	requireEqual(t, "sub", claims.Subject, strconv.FormatInt(buyer.user.ID, 10))
	requireEqual(t, "lifetime in seconds", claims.ExpiresAt-claims.IssuedAt, int64(tokenTTL.Seconds()))

	// The token is only useful if the server accepts it.
	parsed, err := ts.server.tokens.Parse(buyer.token)
	if err != nil {
		t.Fatalf("parse issued token: %v", err)
	}
	requireEqual(t, "parsed role", parsed.Role, auth.RoleBuyer)
}

// TestMe covers the account route behind the bearer token.
func TestMe(t *testing.T) {
	ts := newTestServer(t)

	res := ts.do(http.MethodGet, "/api/auth/me", "", nil).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	res = ts.do(http.MethodGet, "/api/auth/me", "not-a-token", nil).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "invalid token")

	buyer := ts.freshBuyer()

	var me userResponse
	ts.do(http.MethodGet, "/api/auth/me", buyer.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &me)

	requireEqual(t, "id", me.ID, buyer.user.ID)
	requireEqual(t, "phone", me.Phone, buyer.user.Phone)
	requireEqual(t, "role", me.Role, auth.RoleBuyer)
}

// requestCode asks for a login code and returns the dev code.
func (ts *testServer) requestCode(t *testing.T, phone string) string {
	t.Helper()

	res := ts.do(http.MethodPost, "/api/auth/send-otp", "",
		sendOTPRequest{Phone: phone, Role: auth.RoleBuyer}).
		requireStatus(t, http.StatusOK)

	var otp sendOTPResponse
	res.decode(t, &otp)

	return otp.DevCode
}

func TestPasswordSetChangeAndLogin(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	// Without a password set, password login must fail with 401.
	res := ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Phone:    buyer.user.Phone,
		Password: "Password123",
	}).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "invalid credentials")

	// Enforce minimum password length (8 characters).
	res = ts.do(http.MethodPost, "/api/auth/set-password", buyer.token, setPasswordRequest{
		NewPassword: "short",
	}).requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), auth.ErrPasswordTooShort.Error())

	// Initial password setup after OTP signup does not require current_password.
	ts.do(http.MethodPost, "/api/auth/set-password", buyer.token, setPasswordRequest{
		NewPassword: "Password123",
	}).requireStatus(t, http.StatusOK)

	// /me now reports has_password=true.
	var me userResponse
	ts.do(http.MethodGet, "/api/auth/me", buyer.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &me)
	requireEqual(t, "has_password", me.HasPassword, true)

	// Login with phone + password succeeds (including formatted Persian digits).
	var loginResp authResponse
	ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Phone:    "0" + buyer.user.Phone,
		Password: "Password123",
	}).requireStatus(t, http.StatusOK).decode(t, &loginResp)
	requireEqual(t, "login user id", loginResp.User.ID, buyer.user.ID)

	// Wrong password is rejected.
	res = ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Identifier: buyer.user.Phone,
		Password:   "WrongPass123",
	}).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "invalid credentials")

	// Changing an existing password requires valid current_password.
	res = ts.do(http.MethodPost, "/api/auth/set-password", buyer.token, setPasswordRequest{
		CurrentPassword: "WrongCurrent",
		NewPassword:     "NewPassword123",
	}).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "invalid current password")

	ts.do(http.MethodPost, "/api/auth/set-password", buyer.token, setPasswordRequest{
		CurrentPassword: "Password123",
		NewPassword:     "NewPassword123",
	}).requireStatus(t, http.StatusOK)

	// Old password fails; new password succeeds.
	ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Identifier: buyer.user.Phone,
		Password:   "Password123",
	}).requireStatus(t, http.StatusUnauthorized)

	ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Identifier: buyer.user.Phone,
		Password:   "NewPassword123",
	}).requireStatus(t, http.StatusOK)
}

func TestEmailVerificationAndEmailLogin(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()
	other := ts.freshBuyer()

	// Set a password so we can also test login with email afterwards.
	ts.do(http.MethodPost, "/api/auth/set-password", buyer.token, setPasswordRequest{
		NewPassword: "Password123",
	}).requireStatus(t, http.StatusOK)

	// Reject invalid email address.
	res := ts.do(http.MethodPost, "/api/auth/send-email-verification", buyer.token, sendEmailVerificationRequest{
		Email: "not-an-email",
	}).requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid email address")

	// Send verification email.
	var sendResp sendEmailVerificationResponse
	ts.do(http.MethodPost, "/api/auth/send-email-verification", buyer.token, sendEmailVerificationRequest{
		Email: "Buyer@Omderah.ir",
	}).requireStatus(t, http.StatusOK).decode(t, &sendResp)
	requireEqual(t, "normalized email", sendResp.Email, "buyer@omderah.ir")
	if sendResp.DevToken == "" {
		t.Fatal("expected dev_token when console email adapter is active")
	}

	sentEmails := ts.emailConsole.Sent()
	if len(sentEmails) != 1 || sentEmails[0].To != "buyer@omderah.ir" {
		t.Fatalf("unexpected sent emails: %+v", sentEmails)
	}
	if !strings.Contains(sentEmails[0].Body, sendResp.DevToken) {
		t.Fatalf("verification email body missing token: %q", sentEmails[0].Body)
	}

	// Another user cannot claim the same email.
	res = ts.do(http.MethodPost, "/api/auth/send-email-verification", other.token, sendEmailVerificationRequest{
		Email: "buyer@omderah.ir",
	}).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "email is already in use")

	// Verify email using token.
	var verifyResp struct {
		Message string       `json:"message"`
		User    userResponse `json:"user"`
	}
	ts.do(http.MethodPost, "/api/auth/verify-email", "", verifyEmailRequest{
		Token: sendResp.DevToken,
	}).requireStatus(t, http.StatusOK).decode(t, &verifyResp)
	requireEqual(t, "verified email", verifyResp.User.Email, "buyer@omderah.ir")
	requireEqual(t, "email_verified", verifyResp.User.EmailVerified, true)

	// Reusing the same token fails.
	ts.do(http.MethodPost, "/api/auth/verify-email", "", verifyEmailRequest{
		Token: sendResp.DevToken,
	}).requireStatus(t, http.StatusBadRequest)

	// Login with email + password succeeds.
	var loginResp authResponse
	ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Email:    "BUYER@OMDERAH.IR",
		Password: "Password123",
	}).requireStatus(t, http.StatusOK).decode(t, &loginResp)
	requireEqual(t, "email login user id", loginResp.User.ID, buyer.user.ID)
	requireEqual(t, "email login verified", loginResp.User.EmailVerified, true)

	// Resending verification for an already verified email is rejected.
	res = ts.do(http.MethodPost, "/api/auth/send-email-verification", buyer.token, sendEmailVerificationRequest{
		Email: "buyer@omderah.ir",
	}).requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "email is already verified")
}

func TestForgotAndResetPasswordFlow(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	// Attach and verify an email on buyer.
	var sendResp sendEmailVerificationResponse
	ts.do(http.MethodPost, "/api/auth/send-email-verification", buyer.token, sendEmailVerificationRequest{
		Email: "reset@omderah.ir",
	}).requireStatus(t, http.StatusOK).decode(t, &sendResp)
	ts.do(http.MethodPost, "/api/auth/verify-email", "", verifyEmailRequest{
		Token: sendResp.DevToken,
	}).requireStatus(t, http.StatusOK)

	// Unknown email returns generic 200 (no user enumeration), and sends no email.
	unknownRes := ts.do(http.MethodPost, "/api/auth/forgot-password", "", forgotPasswordRequest{
		Email: "nobody@omderah.ir",
	}).requireStatus(t, http.StatusOK)

	// Existing email returns the exact same generic 200 payload.
	knownRes := ts.do(http.MethodPost, "/api/auth/forgot-password", "", forgotPasswordRequest{
		Email: "reset@omderah.ir",
	}).requireStatus(t, http.StatusOK)

	if string(unknownRes.body) != string(knownRes.body) {
		t.Fatalf("forgot-password response differs for unknown vs known account: %q vs %q",
			string(unknownRes.body), string(knownRes.body))
	}

	sent := ts.emailConsole.Sent()
	// Email 0 was verification; email 1 must be password reset.
	if len(sent) != 2 || sent[1].To != "reset@omderah.ir" {
		t.Fatalf("expected 2 emails (verify + reset), got %+v", sent)
	}

	tokenIdx := strings.Index(sent[1].Body, "Token: ")
	if tokenIdx < 0 {
		t.Fatalf("reset email missing Token line: %q", sent[1].Body)
	}
	resetToken := strings.TrimSpace(sent[1].Body[tokenIdx+len("Token: "):])

	// Enforce min password length on reset.
	ts.do(http.MethodPost, "/api/auth/reset-password", "", resetPasswordRequest{
		Token:       resetToken,
		NewPassword: "123",
	}).requireStatus(t, http.StatusBadRequest)

	// Complete password reset.
	ts.do(http.MethodPost, "/api/auth/reset-password", "", resetPasswordRequest{
		Token:       resetToken,
		NewPassword: "ResetPassword99",
	}).requireStatus(t, http.StatusOK)

	// Reset token cannot be reused.
	ts.do(http.MethodPost, "/api/auth/reset-password", "", resetPasswordRequest{
		Token:       resetToken,
		NewPassword: "AnotherPassword99",
	}).requireStatus(t, http.StatusBadRequest)

	// Login with the newly reset password works.
	var loginResp authResponse
	ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Email:    "reset@omderah.ir",
		Password: "ResetPassword99",
	}).requireStatus(t, http.StatusOK).decode(t, &loginResp)
	requireEqual(t, "reset login user id", loginResp.User.ID, buyer.user.ID)

	// Forgot-password for an SMS-only user (no email) dispatches via SMS.
	smsOnly := ts.freshSeller()
	beforeSMS := len(ts.smsConsole.Sent())
	ts.do(http.MethodPost, "/api/auth/forgot-password", "", forgotPasswordRequest{
		Phone: "0" + smsOnly.user.Phone,
	}).requireStatus(t, http.StatusOK)

	afterSMS := ts.smsConsole.Sent()
	if len(afterSMS) != beforeSMS+1 || afterSMS[len(afterSMS)-1].Kind != "message" {
		t.Fatalf("expected SMS reset message, got %+v", afterSMS)
	}
}

func TestExpiredAuthTokensReturnGone(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	expiredRaw := "expired-raw-token"
	past := time.Now().Add(-time.Hour)
	if err := ts.server.store.PrepareEmailVerification(
		context.Background(),
		buyer.user.ID,
		"late@omderah.ir",
		auth.HashToken(expiredRaw),
		past.Unix(),
		past.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatalf("seed expired verification token: %v", err)
	}

	ts.do(http.MethodPost, "/api/auth/verify-email", "", verifyEmailRequest{
		Token: expiredRaw,
	}).requireStatus(t, http.StatusGone)

	expiredResetRaw := "expired-reset-token"
	if err := ts.server.store.CreatePasswordResetToken(
		context.Background(),
		buyer.user.ID,
		auth.HashToken(expiredResetRaw),
		"",
		past.Unix(),
		past.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatalf("seed expired reset token: %v", err)
	}

	ts.do(http.MethodPost, "/api/auth/reset-password", "", resetPasswordRequest{
		Token:       expiredResetRaw,
		NewPassword: "ValidPassword123",
	}).requireStatus(t, http.StatusGone)
}
