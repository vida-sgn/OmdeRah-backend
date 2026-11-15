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
	"syscall"
	"time"

	"omderah-backend/internal/db"
)

const (
	// listenAddr is the port the Next.js dev server proxies to.
	listenAddr = ":8080"
	// defaultDatabasePath is relative to the backend/ directory.
	defaultDatabasePath = "omderah.db"
	// allowedOrigin is the Next.js dev server.
	allowedOrigin = "http://localhost:3000"

	shutdownGracePeriod = 5 * time.Second
)

// server carries the dependencies shared by the HTTP handlers.
type server struct {
	store *db.Store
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

	srv := &server{store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /api/categories", srv.handleCategories)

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
		log.Printf("listening on http://localhost%s (database: %s)", listenAddr, databasePath)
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
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Max-Age", "600")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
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
