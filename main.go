// Command omderah-backend serves the OmdeRah wholesale marketplace API.
//
// It uses only the Go standard library on top of a pure Go SQLite driver, so it
// builds without CGO: `cd backend && go run .` listens on http://localhost:8080.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

const (
	// listenAddr is the port the Next.js dev server proxies to.
	listenAddr = ":8080"
	// defaultDatabasePath is relative to the backend/ directory.
	defaultDatabasePath = "omderah.db"
	// defaultUploadDir keeps the registration documents next to the database;
	// it is gitignored and created on start.
	defaultUploadDir = "uploads"
	// allowedOrigin is the Next.js dev server.
	allowedOrigin = "http://localhost:3000"

	// defaultPerPage matches the page size of the search page; maxPerPage caps
	// the page size a client may ask for.
	defaultPerPage = 12
	maxPerPage     = 100

	// maxRequestBody caps the JSON bodies of the auth endpoints.
	maxRequestBody = 8 << 10

	shutdownGracePeriod = 5 * time.Second
)

// server carries the dependencies shared by the HTTP handlers.
type server struct {
	store     *db.Store
	tokens    *auth.Tokens
	uploadDir string
}

func main() {
	if err := run(); err != nil {
		log.Fatalf("omderah-backend: %v", err)
	}
}

func run() error {
	databasePath := os.Getenv("OMDERAH_DB")
	if databasePath == "" {
		databasePath = defaultDatabasePath
	}

	store, err := db.Open(databasePath)
	if err != nil {
		return err
	}
	defer store.Close()

	// Production must set JWT_SECRET; the fallback only exists so a fresh clone
	// runs without configuration.
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		jwtSecret = auth.DevSecret
		log.Print("JWT_SECRET is not set: falling back to the development secret, set JWT_SECRET in production")
	}

	uploadDir := os.Getenv("OMDERAH_UPLOAD_DIR")
	if uploadDir == "" {
		uploadDir = defaultUploadDir
	}
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return fmt.Errorf("create upload directory %s: %w", uploadDir, err)
	}

	srv := &server{store: store, tokens: auth.NewTokens(jwtSecret, tokenTTL), uploadDir: uploadDir}

	mux := srv.routes()

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           withCORS(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("listening on http://localhost%s (database: %s, uploads: %s)", listenAddr, databasePath, uploadDir)
		serveErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("listen on %s: %w", listenAddr, err)
		}
		return nil
	case <-ctx.Done():
		log.Print("shutdown signal received, draining connections")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGracePeriod)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	return nil
}

// routes registers every endpoint of the API. The tests build the same mux, so
// the routing table they exercise is the one the command serves.
func (s *server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /api/categories", s.handleCategories)
	mux.HandleFunc("GET /api/products", s.handleProducts)
	mux.HandleFunc("GET /api/products/facets", s.handleProductFacets)
	mux.HandleFunc("GET /api/products/{id}", s.handleProduct)
	mux.HandleFunc("GET /api/suppliers", s.handleSuppliers)
	mux.HandleFunc("GET /api/suppliers/{id}", s.handleSupplier)
	// Buy requests of the home page are public; the buyer dashboard routes are
	// buyer-only and scoped to the caller.
	mux.HandleFunc("GET /api/buy-requests", s.handleBuyRequests)
	mux.Handle("POST /api/buyer/requests", s.authRequired(http.HandlerFunc(s.handleCreateBuyRequest)))
	mux.Handle("GET /api/buyer/requests", s.authRequired(http.HandlerFunc(s.handleMyBuyRequests)))
	mux.Handle("GET /api/buyer/requests/{id}", s.authRequired(http.HandlerFunc(s.handleMyBuyRequest)))
	mux.Handle("GET /api/buyer/orders", s.authRequired(http.HandlerFunc(s.handleMyOrders)))
	mux.Handle("GET /api/buyer/orders/{id}", s.authRequired(http.HandlerFunc(s.handleMyOrder)))
	// Saved products are the bookmarks of the product page, one row per buyer
	// and product.
	mux.Handle("GET /api/buyer/saved-products", s.authRequired(http.HandlerFunc(s.handleSavedProducts)))
	mux.Handle("POST /api/buyer/saved-products", s.authRequired(http.HandlerFunc(s.handleSaveProduct)))
	mux.Handle("DELETE /api/buyer/saved-products/{product_id}", s.authRequired(http.HandlerFunc(s.handleUnsaveProduct)))
	// Placing an order from an agreed negotiation: the seller side reads the
	// same rows and moves them along the delivery stages.
	mux.Handle("POST /api/buyer/orders", s.authRequired(http.HandlerFunc(s.handleCreateBuyerOrder)))
	mux.Handle("GET /api/seller/orders", s.authRequired(http.HandlerFunc(s.handleSellerOrders)))
	mux.Handle("PATCH /api/seller/orders/{id}", s.authRequired(http.HandlerFunc(s.handleSellerOrderStatus)))
	// Negotiations: the buyer dashboard lists its threads, the seller dashboard
	// the same rows from the seller side; both carry the chat, the proposals
	// and the invoice preview.
	mux.Handle("GET /api/buyer/negotiations", s.authRequired(http.HandlerFunc(s.handleBuyerNegotiations)))
	mux.Handle("POST /api/buyer/negotiations", s.authRequired(http.HandlerFunc(s.handleCreateBuyerNegotiation)))
	mux.Handle("GET /api/buyer/negotiations/{id}", s.authRequired(http.HandlerFunc(s.handleBuyerNegotiation)))
	mux.Handle("GET /api/buyer/negotiations/{id}/invoice", s.authRequired(http.HandlerFunc(s.handleBuyerNegotiationInvoice)))
	mux.Handle("POST /api/buyer/negotiations/{id}/messages", s.authRequired(http.HandlerFunc(s.handleBuyerNegotiationMessage)))
	mux.Handle("POST /api/buyer/negotiations/{id}/proposals", s.authRequired(http.HandlerFunc(s.handleBuyerNegotiationProposal)))
	mux.Handle("POST /api/buyer/negotiations/{id}/proposals/{proposalId}/accept", s.authRequired(http.HandlerFunc(s.handleBuyerProposalAccept)))
	mux.Handle("GET /api/seller/negotiations", s.authRequired(http.HandlerFunc(s.handleSellerNegotiations)))
	mux.Handle("GET /api/seller/negotiations/{id}", s.authRequired(http.HandlerFunc(s.handleSellerNegotiation)))
	mux.Handle("POST /api/seller/negotiations/{id}/messages", s.authRequired(http.HandlerFunc(s.handleSellerNegotiationMessage)))
	mux.Handle("POST /api/seller/negotiations/{id}/proposals", s.authRequired(http.HandlerFunc(s.handleSellerNegotiationProposal)))
	// Seller dashboard: the seeded showcase blocks plus the live counts, and the
	// products the caller publishes for its own shop.
	mux.Handle("GET /api/seller/dashboard", s.authRequired(http.HandlerFunc(s.handleSellerDashboard)))
	mux.Handle("GET /api/seller/products", s.authRequired(http.HandlerFunc(s.handleSellerProducts)))
	mux.Handle("POST /api/seller/products", s.authRequired(http.HandlerFunc(s.handleCreateSellerProduct)))
	// The CSV report of the dashboard's "دریافت گزارش" button.
	mux.Handle("GET /api/seller/report", s.authRequired(http.HandlerFunc(s.handleSellerReport)))
	mux.HandleFunc("POST /api/auth/send-otp", s.handleSendOTP)
	mux.HandleFunc("POST /api/auth/verify-otp", s.handleVerifyOTP)
	mux.Handle("GET /api/auth/me", s.authRequired(http.HandlerFunc(s.handleMe)))
	// Supplier registration wizard: seller-only, one dossier per account.
	mux.Handle("POST /api/supplier-registrations", s.authRequired(http.HandlerFunc(s.handleCreateRegistration)))
	mux.Handle("GET /api/supplier-registrations/me", s.authRequired(http.HandlerFunc(s.handleMyRegistration)))
	mux.Handle("GET /api/supplier-registrations/{id}", s.authRequired(http.HandlerFunc(s.handleRegistration)))
	mux.Handle("PATCH /api/supplier-registrations/{id}/step1", s.authRequired(http.HandlerFunc(s.handleStep1)))
	mux.Handle("PATCH /api/supplier-registrations/{id}/step2", s.authRequired(http.HandlerFunc(s.handleStep2)))
	mux.Handle("PATCH /api/supplier-registrations/{id}/step3", s.authRequired(http.HandlerFunc(s.handleStep3)))
	mux.Handle("POST /api/supplier-registrations/{id}/documents", s.authRequired(http.HandlerFunc(s.handleUploadDocument)))
	mux.Handle("POST /api/supplier-registrations/{id}/submit", s.authRequired(http.HandlerFunc(s.handleSubmitRegistration)))

	return mux
}

// handleHealth reports liveness; it is used by the frontend and by monitoring.
func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleCategories returns every category stored in SQLite, in display order.
func (s *server) handleCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := s.store.Categories(r.Context())
	if err != nil {
		log.Printf("list categories: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load categories"})
		return
	}

	writeJSON(w, http.StatusOK, categories)
}

// withCORS answers preflight requests and only ever echoes the Next.js dev origin.
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")

		if r.Header.Get("Origin") == allowedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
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

// authRequired rejects requests without a valid bearer token and hands the
// claims to the wrapped handler; protected routes reuse it.
func (s *server) authRequired(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}

		claims, err := s.tokens.Parse(raw)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid token")
			return
		}

		next.ServeHTTP(w, r.WithContext(withClaims(r.Context(), claims)))
	})
}

// bearerToken extracts the credentials of an "Authorization: Bearer <token>"
// header.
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

// claimsKey types the context slot holding the claims of the caller.
type claimsKey struct{}

func withClaims(ctx context.Context, claims *auth.Claims) context.Context {
	return context.WithValue(ctx, claimsKey{}, claims)
}

// claimsFrom returns the claims stored by authRequired.
func claimsFrom(ctx context.Context) (*auth.Claims, bool) {
	claims, ok := ctx.Value(claimsKey{}).(*auth.Claims)
	return claims, ok
}

// decodeJSON reads a small JSON body into target, answering 400 on garbage.
func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)

	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}

	return true
}

// writeJSON encodes payload as UTF-8 JSON (Persian titles stay unescaped).
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)

	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(payload); err != nil {
		log.Printf("write response: %v", err)
	}
}

// writeError reports a failure as {"error": "..."} instead of a bare status.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// listResponse is the pagination envelope shared by the list endpoints.
type listResponse struct {
	Items      any `json:"items"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	TotalPages int `json:"total_pages"`
}

// writeList wraps a page of items in the listResponse envelope.
func writeList(w http.ResponseWriter, items any, total, page, perPage int) {
	totalPages := 0
	if total > 0 && perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}

	writeJSON(w, http.StatusOK, listResponse{
		Items:      items,
		Total:      total,
		Page:       page,
		PerPage:    perPage,
		TotalPages: totalPages,
	})
}

// pagination reads page/per_page, clamping them to sane values.
func pagination(r *http.Request) (page, perPage int) {
	page, perPage = 1, defaultPerPage

	if value, ok := intParam(r, "page"); ok && value > 0 {
		page = int(value)
	}
	if value, ok := intParam(r, "per_page"); ok && value > 0 {
		perPage = int(value)
	}
	if perPage > maxPerPage {
		perPage = maxPerPage
	}

	return page, perPage
}

// intParam reads a non-negative integer query parameter. ok is false when the
// parameter is absent or not a number, which lets callers treat it as unset.
func intParam(r *http.Request, name string) (value int64, ok bool) {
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

// boolParam reads a flag query parameter; anything unrecognised is false.
func boolParam(r *http.Request, name string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
