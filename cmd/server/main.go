// Command omderah-backend serves the OmdeRah wholesale marketplace API.
//
// It uses only the Go standard library on top of a pure Go SQLite driver, so it
// builds without CGO: `go run ./cmd/server` listens on http://localhost:8080.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
	"omderah-backend/internal/email"
	authhandler "omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/common"
	"omderah-backend/internal/handlers/router"
	"omderah-backend/internal/sms"
)

const (
	listenAddr          = ":8080"
	defaultDatabasePath = "omderah.db"
	defaultUploadDir    = "uploads"
	shutdownGracePeriod = 5 * time.Second
)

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

	smsService, err := sms.NewFromEnv()
	if err != nil {
		return fmt.Errorf("configure sms service: %w", err)
	}
	log.Printf("sms provider: %s", smsService.ProviderName())

	emailService, err := email.NewFromEnv()
	if err != nil {
		return fmt.Errorf("configure email service: %w", err)
	}
	log.Printf("email provider: %s", emailService.ProviderName())

	appBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/")
	if appBaseURL == "" {
		appBaseURL = common.AllowedOrigin
	}

	if err := common.SeedAdminFromEnv(context.Background(), store); err != nil {
		return fmt.Errorf("seed admin account: %w", err)
	}

	srv := &common.Server{
		Store:      store,
		Tokens:     auth.NewTokens(jwtSecret, authhandler.TokenTTL),
		SMS:        smsService,
		Email:      emailService,
		AppBaseURL: appBaseURL,
		UploadDir:  uploadDir,
	}

	mux := router.NewMux(srv)

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           common.WithCORS(mux),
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

func seedAdminFromEnv(ctx context.Context, store *db.Store) error {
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
