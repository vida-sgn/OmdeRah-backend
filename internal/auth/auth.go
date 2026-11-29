// Package auth holds the phone/role validation and the JWT handling of the
// phone-OTP login flow.
package auth

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// DevSecret is the JWT secret used when JWT_SECRET is unset. It is only
// acceptable for local development; production deployments must set the
// environment variable.
const DevSecret = "dev-secret-change-me"

// Account roles in the marketplace.
// ValidRole intentionally permits only buyer and seller for public OTP signup.
const (
	RoleBuyer  = "buyer"
	RoleSeller = "seller"
	RoleAdmin  = "admin"
)

// RoleSupplier is the role id the login form's tabs use
// (components/auth/AuthForm.tsx). It is only an alias: seller is the canonical
// role, so it is never stored nor signed into a token.
const RoleSupplier = "supplier"

// ErrInvalidToken is returned for tokens that are malformed, tampered with or
// expired.
var ErrInvalidToken = errors.New("invalid token")

// Tokens issues and verifies HS256 access tokens.
type Tokens struct {
	secret []byte
	ttl    time.Duration
}

// NewTokens builds an issuer whose tokens live for ttl.
func NewTokens(secret string, ttl time.Duration) *Tokens {
	return &Tokens{secret: []byte(secret), ttl: ttl}
}

// Claims is the payload of an access token.
type Claims struct {
	UserID int64  `json:"user_id"`
	Phone  string `json:"phone"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

// Issue signs a token for one user.
func (t *Tokens) Issue(userID int64, phone, role string, now time.Time) (string, error) {
	claims := Claims{
		UserID: userID,
		Phone:  phone,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   fmt.Sprintf("%d", userID),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(t.ttl)),
		},
	}

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(t.secret)
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}

	return signed, nil
}

// Parse verifies the signature, the signing algorithm and the expiry.
func (t *Tokens) Parse(raw string) (*Claims, error) {
	claims := &Claims{}

	token, err := jwt.ParseWithClaims(raw, claims,
		func(*jwt.Token) (any, error) { return t.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !token.Valid || claims.UserID <= 0 {
		return nil, ErrInvalidToken
	}

	return claims, nil
}

// CanonicalRole maps an incoming role onto the one that is stored and signed:
// the form's "supplier" tab means the "seller" account.
func CanonicalRole(role string) string {
	if role == RoleSupplier {
		return RoleSeller
	}

	return role
}

// ValidRole reports whether role is a supported self-signup role (buyer or seller).
func ValidRole(role string) bool {
	switch role {
	case RoleBuyer, RoleSeller:
		return true
	default:
		return false
	}
}

// ValidAccountRole reports whether role is any valid stored account role.
func ValidAccountRole(role string) bool {
	return ValidRole(role) || role == RoleAdmin
}

// NormalizePhone mirrors the frontend (lib/format.ts onlyDigits plus
// AuthForm.normalizePhone): Persian and Arabic-Indic digits become ASCII, every
// other character is dropped, all leading zeros are stripped, and the result
// must be ten digits starting with 9 — the shape isValidMobile accepts.
func NormalizePhone(raw string) (string, bool) {
	var builder strings.Builder

	for _, char := range raw {
		switch {
		case char >= '۰' && char <= '۹': // Persian digits
			builder.WriteRune('0' + (char - '۰'))
		case char >= '٠' && char <= '٩': // Arabic-Indic digits
			builder.WriteRune('0' + (char - '٠'))
		case char >= '0' && char <= '9':
			builder.WriteRune(char)
		}
	}

	digits := strings.TrimLeft(builder.String(), "0")
	if len(digits) != 10 || digits[0] != '9' {
		return "", false
	}

	return digits, true
}
