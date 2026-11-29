// Package email provides an adapter-based email delivery service for email
// verification and password reset flows.
package email

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Provider is the adapter interface that every email transport must implement.
type Provider interface {
	Name() string
	Send(ctx context.Context, to, subject, body string) error
}

// Service delegates outbound emails to the configured Provider.
type Service struct {
	provider Provider
}

// NewService wraps an explicit Provider.
func NewService(provider Provider) *Service {
	if provider == nil {
		provider = NewConsoleAdapter()
	}
	return &Service{provider: provider}
}

// NewFromEnv selects and configures the active email provider from environment
// variables. When EMAIL_PROVIDER is unset, it defaults to "console".
func NewFromEnv() (*Service, error) {
	name := strings.ToLower(strings.TrimSpace(os.Getenv("EMAIL_PROVIDER")))
	switch name {
	case "", "console", "mock":
		return NewService(NewConsoleAdapter()), nil
	case "smtp":
		port := 587
		if rawPort := strings.TrimSpace(os.Getenv("SMTP_PORT")); rawPort != "" {
			parsed, err := strconv.Atoi(rawPort)
			if err != nil || parsed <= 0 {
				return nil, fmt.Errorf("smtp: invalid SMTP_PORT %q", rawPort)
			}
			port = parsed
		}

		adapter, err := NewSmtpAdapter(SmtpConfig{
			Host:     strings.TrimSpace(os.Getenv("SMTP_HOST")),
			Port:     port,
			Username: strings.TrimSpace(os.Getenv("SMTP_USER")),
			Password: strings.TrimSpace(os.Getenv("SMTP_PASS")),
			From:     strings.TrimSpace(os.Getenv("SMTP_FROM")),
			Timeout:  10 * time.Second,
		})
		if err != nil {
			return nil, err
		}
		return NewService(adapter), nil
	default:
		return nil, fmt.Errorf("unsupported EMAIL_PROVIDER %q", name)
	}
}

// ProviderName returns the identifier of the active email provider.
func (s *Service) ProviderName() string {
	return s.provider.Name()
}

// IsDev reports whether the active provider is the local console/mock adapter.
func (s *Service) IsDev() bool {
	return s.provider.Name() == "console"
}

// Send delivers an email via the active provider.
func (s *Service) Send(ctx context.Context, to, subject, body string) error {
	return s.provider.Send(ctx, to, subject, body)
}
