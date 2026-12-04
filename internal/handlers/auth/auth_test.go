package auth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	authhandler "omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/testutil"
	"strconv"
	"strings"
	"testing"
	"time"

	"omderah-backend/internal/auth"
)

// TestSendOTPNormalizesPhone covers the folding the login form relies on: every
// non-digit is dropped and Persian/Arabic-Indic digits become ASCII.
func TestSendOTPNormalizesPhone(t *testing.T) {
	ts := testutil.NewTestServer(t)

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
			res := ts.Do(http.MethodPost, "/api/auth/send-otp", "",
				authhandler.SendOTPRequest{Phone: testCase.phone, Role: auth.RoleBuyer}).
				RequireStatus(t, http.StatusOK)

			var otp authhandler.SendOTPResponse
			res.Decode(t, &otp)

			testutil.RequireEqual(t, "normalised phone", otp.Phone, "9123456789")
			testutil.RequireEqual(t, "role", otp.Role, auth.RoleBuyer)
			testutil.RequireEqual(t, "dev_code length", len(otp.DevCode), authhandler.OtpCodeDigits)
			testutil.RequireEqual(t, "expires_in_seconds", otp.ExpiresInSeconds, int(authhandler.OtpTTL.Seconds()))

			if _, err := strconv.Atoi(otp.DevCode); err != nil {
				t.Errorf("dev_code %q is not numeric: %v", otp.DevCode, err)
			}
		})
	}
}

// TestSendOTPRejectsInvalidInput covers the two 400 cases of the issue route.
func TestSendOTPRejectsInvalidInput(t *testing.T) {
	ts := testutil.NewTestServer(t)

	res := ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: "12345", Role: auth.RoleBuyer}).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid phone number")

	res = ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: "09123456789", Role: "admin"}).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid role")

	// The login form's "supplier" tab is an alias of seller, never a stored
	// role of its own.
	res = ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: "09123456789", Role: auth.RoleSupplier}).
		RequireStatus(t, http.StatusOK)

	var otp authhandler.SendOTPResponse
	res.Decode(t, &otp)
	testutil.RequireEqual(t, "role", otp.Role, auth.RoleSeller)
}

// TestVerifyOTPWrongCode covers the 401 of a wrong guess: the code survives the
// first misses and still verifies afterwards.
func TestVerifyOTPWrongCode(t *testing.T) {
	ts := testutil.NewTestServer(t)

	sent := ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: "09123456789", Role: auth.RoleBuyer}).
		RequireStatus(t, http.StatusOK)

	var otp authhandler.SendOTPResponse
	sent.Decode(t, &otp)

	res := ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
		authhandler.VerifyOTPRequest{Phone: "09123456789", Code: wrongCode(otp.DevCode)}).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid code")

	ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
		authhandler.VerifyOTPRequest{Phone: "09123456789", Code: otp.DevCode}).
		RequireStatus(t, http.StatusOK)
}

// TestVerifyOTPExpiredCode covers the 410 of a code that outlived its window.
// The code is written through the store, because no route can age one.
func TestVerifyOTPExpiredCode(t *testing.T) {
	ts := testutil.NewTestServer(t)

	past := time.Now().Add(-authhandler.OtpTTL - time.Minute).Unix()
	if err := ts.Server.Store.CreateOTP(context.Background(), "9123456789", "1234", auth.RoleBuyer, past, past); err != nil {
		t.Fatalf("store expired code: %v", err)
	}

	res := ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
		authhandler.VerifyOTPRequest{Phone: "09123456789", Code: "1234"}).
		RequireStatus(t, http.StatusGone)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "code expired")
}

// TestVerifyOTPFifthWrongGuessKillsCode covers the attempt budget: after five
// misses even the right code is refused.
func TestVerifyOTPFifthWrongGuessKillsCode(t *testing.T) {
	ts := testutil.NewTestServer(t)

	sent := ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: "09123456789", Role: auth.RoleBuyer}).
		RequireStatus(t, http.StatusOK)

	var otp authhandler.SendOTPResponse
	sent.Decode(t, &otp)

	for attempt := 1; attempt <= authhandler.OtpMaxAttempts; attempt++ {
		ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
			authhandler.VerifyOTPRequest{Phone: "09123456789", Code: wrongCode(otp.DevCode)}).
			RequireStatus(t, http.StatusUnauthorized)
	}

	res := ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
		authhandler.VerifyOTPRequest{Phone: "09123456789", Code: otp.DevCode}).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid code")
}

// TestSendOTPResendInvalidatesOlderCode covers the resend rule: only the newest
// code of a phone verifies.
func TestSendOTPResendInvalidatesOlderCode(t *testing.T) {
	ts := testutil.NewTestServer(t)

	first := requestCode(ts, t, "09123456789")

	// The code is random, so a resend may repeat it; ask again until the two
	// differ (at most five codes per phone and hour).
	second := first
	for attempt := 0; second == first && attempt < authhandler.OtpMaxPerPhonePerHour-1; attempt++ {
		second = requestCode(ts, t, "09123456789")
	}
	if second == first {
		t.Fatalf("two resends produced the same code %q", first)
	}

	ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
		authhandler.VerifyOTPRequest{Phone: "09123456789", Code: first}).
		RequireStatus(t, http.StatusUnauthorized)

	ts.Do(http.MethodPost, "/api/auth/verify-otp", "",
		authhandler.VerifyOTPRequest{Phone: "09123456789", Code: second}).
		RequireStatus(t, http.StatusOK)
}

// TestSendOTPRateLimit covers the hourly budget of one phone.
func TestSendOTPRateLimit(t *testing.T) {
	ts := testutil.NewTestServer(t)

	for issued := 0; issued < authhandler.OtpMaxPerPhonePerHour; issued++ {
		requestCode(ts, t, "09123456789")
	}

	res := ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: "09123456789", Role: auth.RoleBuyer}).
		RequireStatus(t, http.StatusTooManyRequests)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "too many code requests, try again later")
}

// TestFirstLoginCreatesRoleAndLaterLoginsKeepIt covers the account rule: the
// first code decides the role, later codes never change it.
func TestFirstLoginCreatesRoleAndLaterLoginsKeepIt(t *testing.T) {
	ts := testutil.NewTestServer(t)

	seller := ts.Login("09131234567", auth.RoleSupplier)
	testutil.RequireEqual(t, "role of the new account", seller.User.Role, auth.RoleSeller)
	testutil.RequireEqual(t, "stored phone", seller.User.Phone, "9131234567")

	// The same phone now asks for a buyer code: the account stays a seller.
	buyer := ts.Login("09131234567", auth.RoleBuyer)
	testutil.RequireEqual(t, "role after the second login", buyer.User.Role, auth.RoleSeller)
	testutil.RequireEqual(t, "account id", buyer.User.ID, seller.User.ID)

	var me authhandler.UserResponse
	ts.Do(http.MethodGet, "/api/auth/me", buyer.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &me)
	testutil.RequireEqual(t, "role of /me", me.Role, auth.RoleSeller)
}

// TestTokenClaims covers the JWT payload the guards read.
func TestTokenClaims(t *testing.T) {
	ts := testutil.NewTestServer(t)

	buyer := ts.FreshBuyer()

	parts := strings.Split(buyer.Token, ".")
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

	testutil.RequireEqual(t, "user_id", claims.UserID, buyer.User.ID)
	testutil.RequireEqual(t, "phone", claims.Phone, buyer.User.Phone)
	testutil.RequireEqual(t, "role", claims.Role, auth.RoleBuyer)
	testutil.RequireEqual(t, "sub", claims.Subject, strconv.FormatInt(buyer.User.ID, 10))
	testutil.RequireEqual(t, "lifetime in seconds", claims.ExpiresAt-claims.IssuedAt, int64(authhandler.TokenTTL.Seconds()))

	// The token is only useful if the server accepts it.
	parsed, err := ts.Server.Tokens.Parse(buyer.Token)
	if err != nil {
		t.Fatalf("parse issued token: %v", err)
	}
	testutil.RequireEqual(t, "parsed role", parsed.Role, auth.RoleBuyer)
}

// TestMe covers the account route behind the bearer token.
func TestMe(t *testing.T) {
	ts := testutil.NewTestServer(t)

	res := ts.Do(http.MethodGet, "/api/auth/me", "", nil).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	res = ts.Do(http.MethodGet, "/api/auth/me", "not-a-token", nil).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid token")

	buyer := ts.FreshBuyer()

	var me authhandler.UserResponse
	ts.Do(http.MethodGet, "/api/auth/me", buyer.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &me)

	testutil.RequireEqual(t, "id", me.ID, buyer.User.ID)
	testutil.RequireEqual(t, "phone", me.Phone, buyer.User.Phone)
	testutil.RequireEqual(t, "role", me.Role, auth.RoleBuyer)
}

// requestCode asks for a login code and returns the dev code.
func requestCode(ts *testutil.TestServer, t *testing.T, phone string) string {
	t.Helper()

	res := ts.Do(http.MethodPost, "/api/auth/send-otp", "",
		authhandler.SendOTPRequest{Phone: phone, Role: auth.RoleBuyer}).
		RequireStatus(t, http.StatusOK)

	var otp authhandler.SendOTPResponse
	res.Decode(t, &otp)

	return otp.DevCode
}

func TestPasswordSetChangeAndLogin(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	// Without a password set, password login must fail with 401.
	res := ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Phone:    buyer.User.Phone,
		Password: "Password123",
	}).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid credentials")

	// Enforce minimum password length (8 characters).
	res = ts.Do(http.MethodPost, "/api/auth/set-password", buyer.Token, authhandler.SetPasswordRequest{
		NewPassword: "short",
	}).RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), auth.ErrPasswordTooShort.Error())

	// Initial password setup after OTP signup does not require current_password.
	ts.Do(http.MethodPost, "/api/auth/set-password", buyer.Token, authhandler.SetPasswordRequest{
		NewPassword: "Password123",
	}).RequireStatus(t, http.StatusOK)

	// /me now reports has_password=true.
	var me authhandler.UserResponse
	ts.Do(http.MethodGet, "/api/auth/me", buyer.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &me)
	testutil.RequireEqual(t, "has_password", me.HasPassword, true)

	// Login with phone + password succeeds (including formatted Persian digits).
	var loginResp authhandler.AuthResponse
	ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Phone:    "0" + buyer.User.Phone,
		Password: "Password123",
	}).RequireStatus(t, http.StatusOK).Decode(t, &loginResp)
	testutil.RequireEqual(t, "login user id", loginResp.User.ID, buyer.User.ID)

	// Wrong password is rejected.
	res = ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Identifier: buyer.User.Phone,
		Password:   "WrongPass123",
	}).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid credentials")

	// Changing an existing password requires valid current_password.
	res = ts.Do(http.MethodPost, "/api/auth/set-password", buyer.Token, authhandler.SetPasswordRequest{
		CurrentPassword: "WrongCurrent",
		NewPassword:     "NewPassword123",
	}).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid current password")

	ts.Do(http.MethodPost, "/api/auth/set-password", buyer.Token, authhandler.SetPasswordRequest{
		CurrentPassword: "Password123",
		NewPassword:     "NewPassword123",
	}).RequireStatus(t, http.StatusOK)

	// Old password fails; new password succeeds.
	ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Identifier: buyer.User.Phone,
		Password:   "Password123",
	}).RequireStatus(t, http.StatusUnauthorized)

	ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Identifier: buyer.User.Phone,
		Password:   "NewPassword123",
	}).RequireStatus(t, http.StatusOK)
}

func TestEmailVerificationAndEmailLogin(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()
	other := ts.FreshBuyer()

	// Set a password so we can also test login with email afterwards.
	ts.Do(http.MethodPost, "/api/auth/set-password", buyer.Token, authhandler.SetPasswordRequest{
		NewPassword: "Password123",
	}).RequireStatus(t, http.StatusOK)

	// Reject invalid email address.
	res := ts.Do(http.MethodPost, "/api/auth/send-email-verification", buyer.Token, authhandler.SendEmailVerificationRequest{
		Email: "not-an-email",
	}).RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid email address")

	// Send verification email.
	var sendResp authhandler.SendEmailVerificationResponse
	ts.Do(http.MethodPost, "/api/auth/send-email-verification", buyer.Token, authhandler.SendEmailVerificationRequest{
		Email: "Buyer@Omderah.ir",
	}).RequireStatus(t, http.StatusOK).Decode(t, &sendResp)
	testutil.RequireEqual(t, "normalized email", sendResp.Email, "buyer@omderah.ir")
	if sendResp.DevToken == "" {
		t.Fatal("expected dev_token when console email adapter is active")
	}

	sentEmails := ts.EmailConsole.Sent()
	if len(sentEmails) != 1 || sentEmails[0].To != "buyer@omderah.ir" {
		t.Fatalf("unexpected sent emails: %+v", sentEmails)
	}
	if !strings.Contains(sentEmails[0].Body, sendResp.DevToken) {
		t.Fatalf("verification email body missing token: %q", sentEmails[0].Body)
	}

	// Another user cannot claim the same email.
	res = ts.Do(http.MethodPost, "/api/auth/send-email-verification", other.Token, authhandler.SendEmailVerificationRequest{
		Email: "buyer@omderah.ir",
	}).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "email is already in use")

	// Verify email using token.
	var verifyResp struct {
		Message string                   `json:"message"`
		User    authhandler.UserResponse `json:"user"`
	}
	ts.Do(http.MethodPost, "/api/auth/verify-email", "", authhandler.VerifyEmailRequest{
		Token: sendResp.DevToken,
	}).RequireStatus(t, http.StatusOK).Decode(t, &verifyResp)
	testutil.RequireEqual(t, "verified email", verifyResp.User.Email, "buyer@omderah.ir")
	testutil.RequireEqual(t, "email_verified", verifyResp.User.EmailVerified, true)

	// Reusing the same token fails.
	ts.Do(http.MethodPost, "/api/auth/verify-email", "", authhandler.VerifyEmailRequest{
		Token: sendResp.DevToken,
	}).RequireStatus(t, http.StatusBadRequest)

	// Login with email + password succeeds.
	var loginResp authhandler.AuthResponse
	ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Email:    "BUYER@OMDERAH.IR",
		Password: "Password123",
	}).RequireStatus(t, http.StatusOK).Decode(t, &loginResp)
	testutil.RequireEqual(t, "email login user id", loginResp.User.ID, buyer.User.ID)
	testutil.RequireEqual(t, "email login verified", loginResp.User.EmailVerified, true)

	// Resending verification for an already verified email is rejected.
	res = ts.Do(http.MethodPost, "/api/auth/send-email-verification", buyer.Token, authhandler.SendEmailVerificationRequest{
		Email: "buyer@omderah.ir",
	}).RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "email is already verified")
}

func TestForgotAndResetPasswordFlow(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	// Attach and verify an email on buyer.
	var sendResp authhandler.SendEmailVerificationResponse
	ts.Do(http.MethodPost, "/api/auth/send-email-verification", buyer.Token, authhandler.SendEmailVerificationRequest{
		Email: "reset@omderah.ir",
	}).RequireStatus(t, http.StatusOK).Decode(t, &sendResp)
	ts.Do(http.MethodPost, "/api/auth/verify-email", "", authhandler.VerifyEmailRequest{
		Token: sendResp.DevToken,
	}).RequireStatus(t, http.StatusOK)

	// Unknown email returns generic 200 (no user enumeration), and sends no email.
	unknownRes := ts.Do(http.MethodPost, "/api/auth/forgot-password", "", authhandler.ForgotPasswordRequest{
		Email: "nobody@omderah.ir",
	}).RequireStatus(t, http.StatusOK)

	// Existing email returns the exact same generic 200 payload.
	knownRes := ts.Do(http.MethodPost, "/api/auth/forgot-password", "", authhandler.ForgotPasswordRequest{
		Email: "reset@omderah.ir",
	}).RequireStatus(t, http.StatusOK)

	if string(unknownRes.Body) != string(knownRes.Body) {
		t.Fatalf("forgot-password response differs for unknown vs known account: %q vs %q",
			string(unknownRes.Body), string(knownRes.Body))
	}

	sent := ts.EmailConsole.Sent()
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
	ts.Do(http.MethodPost, "/api/auth/reset-password", "", authhandler.ResetPasswordRequest{
		Token:       resetToken,
		NewPassword: "123",
	}).RequireStatus(t, http.StatusBadRequest)

	// Complete password reset.
	ts.Do(http.MethodPost, "/api/auth/reset-password", "", authhandler.ResetPasswordRequest{
		Token:       resetToken,
		NewPassword: "ResetPassword99",
	}).RequireStatus(t, http.StatusOK)

	// Reset token cannot be reused.
	ts.Do(http.MethodPost, "/api/auth/reset-password", "", authhandler.ResetPasswordRequest{
		Token:       resetToken,
		NewPassword: "AnotherPassword99",
	}).RequireStatus(t, http.StatusBadRequest)

	// Login with the newly reset password works.
	var loginResp authhandler.AuthResponse
	ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Email:    "reset@omderah.ir",
		Password: "ResetPassword99",
	}).RequireStatus(t, http.StatusOK).Decode(t, &loginResp)
	testutil.RequireEqual(t, "reset login user id", loginResp.User.ID, buyer.User.ID)

	// Forgot-password for an SMS-only user (no email) dispatches via SMS.
	smsOnly := ts.FreshSeller()
	beforeSMS := len(ts.SMSConsole.Sent())
	ts.Do(http.MethodPost, "/api/auth/forgot-password", "", authhandler.ForgotPasswordRequest{
		Phone: "0" + smsOnly.User.Phone,
	}).RequireStatus(t, http.StatusOK)

	afterSMS := ts.SMSConsole.Sent()
	if len(afterSMS) != beforeSMS+1 || afterSMS[len(afterSMS)-1].Kind != "message" {
		t.Fatalf("expected SMS reset message, got %+v", afterSMS)
	}
}

func TestExpiredAuthTokensReturnGone(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	expiredRaw := "expired-raw-token"
	past := time.Now().Add(-time.Hour)
	if err := ts.Server.Store.PrepareEmailVerification(
		context.Background(),
		buyer.User.ID,
		"late@omderah.ir",
		auth.HashToken(expiredRaw),
		past.Unix(),
		past.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatalf("seed expired verification token: %v", err)
	}

	ts.Do(http.MethodPost, "/api/auth/verify-email", "", authhandler.VerifyEmailRequest{
		Token: expiredRaw,
	}).RequireStatus(t, http.StatusGone)

	expiredResetRaw := "expired-reset-token"
	if err := ts.Server.Store.CreatePasswordResetToken(
		context.Background(),
		buyer.User.ID,
		auth.HashToken(expiredResetRaw),
		"",
		past.Unix(),
		past.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatalf("seed expired reset token: %v", err)
	}

	ts.Do(http.MethodPost, "/api/auth/reset-password", "", authhandler.ResetPasswordRequest{
		Token:       expiredResetRaw,
		NewPassword: "ValidPassword123",
	}).RequireStatus(t, http.StatusGone)
}

func wrongCode(code string) string {
	if code == "0000" {
		return "1111"
	}
	return "0000"
}
