package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestNormalizePhone covers the folding of the login form: Persian and
// Arabic-Indic digits become ASCII, every other character is dropped and all
// leading zeros are stripped.
func TestNormalizePhone(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{"ascii mobile", "09123456789", "9123456789", true},
		{"persian digits", "۰۹۱۲۳۴۵۶۷۸۹", "9123456789", true},
		{"arabic-indic digits", "٠٩١٢٣٤٥٦٧٨٩", "9123456789", true},
		{"separators", "0912-345-6789", "9123456789", true},
		{"spaces", " 0912 345 6789 ", "9123456789", true},
		{"extra leading zeros", "0009123456789", "9123456789", true},
		{"too short", "0912345678", "", false},
		{"too long", "091234567890", "", false},
		{"does not start with 9", "08123456789", "", false},
		{"letters only", "no digits here", "", false},
		{"empty", "", "", false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := NormalizePhone(testCase.raw)
			if got != testCase.want || ok != testCase.ok {
				t.Fatalf("NormalizePhone(%q) = %q, %v, want %q, %v",
					testCase.raw, got, ok, testCase.want, testCase.ok)
			}
		})
	}
}

// TestCanonicalRole covers the alias of the login form: the "supplier" tab is
// the "seller" account, and only the two canonical roles are valid.
func TestCanonicalRole(t *testing.T) {
	cases := []struct {
		role string
		want string
	}{
		{RoleSupplier, RoleSeller},
		{RoleSeller, RoleSeller},
		{RoleBuyer, RoleBuyer},
		{"admin", "admin"},
	}

	for _, testCase := range cases {
		if got := CanonicalRole(testCase.role); got != testCase.want {
			t.Errorf("CanonicalRole(%q) = %q, want %q", testCase.role, got, testCase.want)
		}
	}

	for _, role := range []string{RoleBuyer, RoleSeller} {
		if !ValidRole(role) {
			t.Errorf("ValidRole(%q) = false", role)
		}
	}
	for _, role := range []string{RoleSupplier, "", "admin"} {
		if ValidRole(role) {
			t.Errorf("ValidRole(%q) = true", role)
		}
	}
}

// TestTokensIssueAndParse covers the round trip and the three ways a token is
// refused: a tampered payload, a foreign secret and an expired lifetime.
func TestTokensIssueAndParse(t *testing.T) {
	tokens := NewTokens("test-secret", time.Hour)
	now := time.Now().Truncate(time.Second)

	raw, err := tokens.Issue(42, "9123456789", RoleSeller, now)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	claims, err := tokens.Parse(raw)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if claims.UserID != 42 || claims.Phone != "9123456789" || claims.Role != RoleSeller {
		t.Errorf("claims = %d/%q/%q, want 42/9123456789/seller",
			claims.UserID, claims.Phone, claims.Role)
	}
	if claims.Subject != "42" {
		t.Errorf("subject = %q, want %q", claims.Subject, "42")
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil {
		t.Fatal("token carries no issued/expiry date")
	}
	if got := claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time); got != time.Hour {
		t.Errorf("lifetime = %s, want 1h", got)
	}

	// A flipped payload character breaks the signature.
	tampered := flipPayloadChar(raw)
	if _, err := tokens.Parse(tampered); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("tampered token = %v, want ErrInvalidToken", err)
	}

	// A token signed with another secret is refused.
	foreign, err := NewTokens("another-secret", time.Hour).Issue(42, "9123456789", RoleSeller, now)
	if err != nil {
		t.Fatalf("issue foreign token: %v", err)
	}
	if _, err := tokens.Parse(foreign); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("foreign token = %v, want ErrInvalidToken", err)
	}

	// An expired token is refused even though its signature is valid.
	expired, err := tokens.Issue(42, "9123456789", RoleSeller, now.Add(-2*time.Hour))
	if err != nil {
		t.Fatalf("issue expired token: %v", err)
	}
	if _, err := tokens.Parse(expired); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("expired token = %v, want ErrInvalidToken", err)
	}

	// Junk and empty strings are refused, never returned as claims.
	for _, junk := range []string{"", "not-a-token", "a.b.c"} {
		if _, err := tokens.Parse(junk); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("Parse(%q) = %v, want ErrInvalidToken", junk, err)
		}
	}
}

// flipPayloadChar changes one character of the payload segment, so the token no
// longer matches its signature.
func flipPayloadChar(raw string) string {
	parts := strings.SplitN(raw, ".", 3)
	if len(parts) != 3 || parts[1] == "" {
		return raw
	}

	payload := []byte(parts[1])
	middle := len(payload) / 2
	if payload[middle] == 'A' {
		payload[middle] = 'B'
	} else {
		payload[middle] = 'A'
	}

	return parts[0] + "." + string(payload) + "." + parts[2]
}

func TestPasswordHashingAndValidation(t *testing.T) {
	if _, err := HashPassword("short7"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("HashPassword short = %v, want ErrPasswordTooShort", err)
	}

	long := strings.Repeat("a", MaxPasswordBytes+1)
	if _, err := HashPassword(long); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("HashPassword long = %v, want ErrPasswordTooLong", err)
	}

	hash, err := HashPassword("strongpass123")
	if err != nil {
		t.Fatalf("HashPassword valid = %v", err)
	}
	if !CheckPassword(hash, "strongpass123") {
		t.Fatal("CheckPassword failed on matching password")
	}
	if CheckPassword(hash, "wrongpass123") {
		t.Fatal("CheckPassword succeeded on wrong password")
	}
	if CheckPassword("", "strongpass123") {
		t.Fatal("CheckPassword succeeded on empty hash")
	}
}

func TestNormalizeEmail(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"  Buyer@Example.COM ", "buyer@example.com", true},
		{"ali.rezaei@omderah.ir", "ali.rezaei@omderah.ir", true},
		{"", "", false},
		{"not-an-email", "", false},
		{"Ali <ali@example.com>", "", false},
		{"user@localhost", "", false},
		{"user@.example.com", "", false},
	}

	for _, tc := range cases {
		got, ok := NormalizeEmail(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizeEmail(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}
