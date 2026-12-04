// Package common provides shared HTTP server dependencies, middleware, and
// JSON/query helpers used across all handler packages.
package common

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
	"omderah-backend/internal/email"
	"omderah-backend/internal/sms"
)

const (
	// AllowedOrigin is the Next.js dev server.
	AllowedOrigin = "http://localhost:3000"

	// DefaultPerPage matches the page size of the search page; MaxPerPage caps
	// the page size a client may ask for.
	DefaultPerPage = 12
	MaxPerPage     = 100

	// MaxRequestBody caps the JSON bodies of the auth endpoints.
	MaxRequestBody = 8 << 10
)

// Server carries the dependencies shared by the HTTP handlers.
type Server struct {
	Store      *db.Store
	Tokens     *auth.Tokens
	SMS        *sms.Service
	Email      *email.Service
	AppBaseURL string
	UploadDir  string
}

// WithCORS answers preflight requests and only ever echoes the Next.js dev origin.
func WithCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")

		if r.Header.Get("Origin") == AllowedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", AllowedOrigin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Max-Age", "600")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// AuthRequired rejects requests without a valid bearer token and hands the
// claims to the wrapped handler; protected routes reuse it.
func (s *Server) AuthRequired(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok {
			WriteError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}

		claims, err := s.Tokens.Parse(raw)
		if err != nil {
			WriteError(w, http.StatusUnauthorized, "invalid token")
			return
		}

		user, err := s.Store.UserByID(r.Context(), claims.UserID)
		if errors.Is(err, db.ErrNotFound) {
			WriteError(w, http.StatusUnauthorized, "invalid token")
			return
		}
		if err != nil {
			log.Printf("auth check user %d: %v", claims.UserID, err)
			WriteError(w, http.StatusInternalServerError, "internal server error")
			return
		}
		if !user.IsActive {
			WriteError(w, http.StatusForbidden, "account is suspended")
			return
		}

		liveClaims := *claims
		liveClaims.Role = user.Role

		next.ServeHTTP(w, r.WithContext(withClaims(r.Context(), &liveClaims)))
	})
}

// AdminRequired enforces that the authenticated caller holds the admin role.
func (s *Server) AdminRequired(next http.Handler) http.Handler {
	return s.AuthRequired(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, ok := ClaimsFrom(r.Context())
		if !ok {
			WriteError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		if claims.Role != auth.RoleAdmin {
			WriteError(w, http.StatusForbidden, "admin access required")
			return
		}

		next.ServeHTTP(w, r)
	}))
}

func bearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}

	return token, true
}

type claimsKey struct{}

func withClaims(ctx context.Context, claims *auth.Claims) context.Context {
	return context.WithValue(ctx, claimsKey{}, claims)
}

// ClaimsFrom returns the claims stored by AuthRequired.
func ClaimsFrom(ctx context.Context) (*auth.Claims, bool) {
	claims, ok := ctx.Value(claimsKey{}).(*auth.Claims)
	return claims, ok
}

// DecodeJSON reads a small JSON body into target, answering 400 on garbage.
func DecodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBody)

	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return false
	}

	return true
}

// WriteJSON encodes payload as UTF-8 JSON (Persian titles stay unescaped).
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)

	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(payload); err != nil {
		log.Printf("write response: %v", err)
	}
}

// WriteError reports a failure as {"error": "..."} instead of a bare status.
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, map[string]string{"error": message})
}

// ListResponse is the pagination envelope shared by the list endpoints.
type ListResponse struct {
	Items      any `json:"items"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	TotalPages int `json:"total_pages"`
}

// WriteList wraps a page of items in the ListResponse envelope.
func WriteList(w http.ResponseWriter, items any, total, page, perPage int) {
	totalPages := 0
	if total > 0 && perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}

	WriteJSON(w, http.StatusOK, ListResponse{
		Items:      items,
		Total:      total,
		Page:       page,
		PerPage:    perPage,
		TotalPages: totalPages,
	})
}

// Pagination reads page/per_page, clamping them to sane values.
func Pagination(r *http.Request) (page, perPage int) {
	page, perPage = 1, DefaultPerPage

	if value, ok := IntParam(r, "page"); ok && value > 0 {
		page = int(value)
	}
	if value, ok := IntParam(r, "per_page"); ok && value > 0 {
		perPage = int(value)
	}
	if perPage > MaxPerPage {
		perPage = MaxPerPage
	}

	return page, perPage
}

// IntParam reads a non-negative integer query parameter. ok is false when the
// parameter is absent or not a number, which lets callers treat it as unset.
func IntParam(r *http.Request, name string) (value int64, ok bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return 0, false
	}

	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, false
	}

	return value, true
}

// BoolParam reads a flag query parameter; anything unrecognised is false.
func BoolParam(r *http.Request, name string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// SellerArea enforces that the authenticated caller holds the seller role.
func (s *Server) SellerArea(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := ClaimsFrom(r.Context())
	if !ok {
		WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return nil, false
	}

	if claims.Role != auth.RoleSeller {
		WriteError(w, http.StatusForbidden, "only seller accounts can use the seller area")
		return nil, false
	}

	return claims, true
}

// BuyerOnly enforces that the authenticated caller holds the buyer role.
func (s *Server) BuyerOnly(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := ClaimsFrom(r.Context())
	if !ok {
		WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return nil, false
	}

	if claims.Role != auth.RoleBuyer {
		WriteError(w, http.StatusForbidden, "only buyer accounts can use the buyer area")
		return nil, false
	}

	return claims, true
}

// DateRange parses optional unix-second `from` and `to` query parameters.
func DateRange(w http.ResponseWriter, r *http.Request) (from, to int64, ok bool) {
	for _, param := range []struct {
		name   string
		target *int64
	}{
		{"from", &from},
		{"to", &to},
	} {
		raw := strings.TrimSpace(r.URL.Query().Get(param.name))
		if raw == "" {
			continue
		}

		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			WriteError(w, http.StatusBadRequest, param.name+" must be unix seconds")
			return 0, 0, false
		}

		*param.target = value
	}

	return from, to, true
}

// SeedAdminFromEnv ensures the configured admin user exists when ADMIN_PHONE
// and ADMIN_PASSWORD are both set.
func SeedAdminFromEnv(ctx context.Context, store *db.Store) error {
	rawPhone := strings.TrimSpace(os.Getenv("ADMIN_PHONE"))
	rawPassword := os.Getenv("ADMIN_PASSWORD")
	if rawPhone == "" && rawPassword == "" {
		return nil
	}
	if rawPhone == "" || rawPassword == "" {
		return errors.New("both ADMIN_PHONE and ADMIN_PASSWORD must be set together")
	}

	phone, ok := auth.NormalizePhone(rawPhone)
	if !ok {
		return fmt.Errorf("invalid ADMIN_PHONE %q", rawPhone)
	}
	hash, err := auth.HashPassword(rawPassword)
	if err != nil {
		return fmt.Errorf("invalid ADMIN_PASSWORD: %w", err)
	}

	if _, err := store.EnsureAdminUser(ctx, phone, hash, time.Now().Unix()); err != nil {
		return err
	}
	log.Printf("admin seed ensured for %s", phone)
	return nil
}
