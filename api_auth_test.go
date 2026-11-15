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
