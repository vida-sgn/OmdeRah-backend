// Package sms provides an adapter-based SMS delivery service for OTP codes,
// transactional messages, and provider pattern templates.
package sms

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// Provider is the adapter interface that every SMS gateway must implement.
type Provider interface {
	Name() string
	SendOTP(ctx context.Context, phone, code string) error
	SendMessage(ctx context.Context, phone, text string) error
	SendPattern(ctx context.Context, phone, patternCode string, params []string) error
}

// Service delegates SMS operations to the configured Provider.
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

// NewFromEnv selects and configures the active SMS provider from environment
// variables. When SMS_PROVIDER is unset, it defaults to "console".
func NewFromEnv() (*Service, error) {
	name := strings.ToLower(strings.TrimSpace(os.Getenv("SMS_PROVIDER")))
	switch name {
	case "", "console", "mock":
		return NewService(NewConsoleAdapter()), nil
	case "melipayamak":
		adapter, err := NewMelipayamakAdapter(MelipayamakConfig{
			Username:  strings.TrimSpace(os.Getenv("MELIPAYAMAK_USERNAME")),
			Password:  strings.TrimSpace(os.Getenv("MELIPAYAMAK_PASSWORD")),
			From:      strings.TrimSpace(os.Getenv("MELIPAYAMAK_FROM")),
			OTPBodyID: strings.TrimSpace(os.Getenv("MELIPAYAMAK_OTP_BODY_ID")),
			BaseURL:   strings.TrimSpace(os.Getenv("MELIPAYAMAK_BASE_URL")),
			Timeout:   10 * time.Second,
		})
		if err != nil {
			return nil, err
		}
		return NewService(adapter), nil
	// case "kavenegar":
	// 	// Future provider: plug KavenegarAdapter here using KAVENEGAR_API_KEY,
	// 	// KAVENEGAR_SENDER, and KAVENEGAR_OTP_TEMPLATE with zero changes to
	// 	// auth handlers or business logic.
	default:
		return nil, fmt.Errorf("unsupported SMS_PROVIDER %q", name)
	}
}

// ProviderName returns the identifier of the active SMS provider.
func (s *Service) ProviderName() string {
	return s.provider.Name()
}

// IsDev reports whether the active provider is the local console/mock adapter.
func (s *Service) IsDev() bool {
	return s.provider.Name() == "console"
}

// SendOTP sends a one-time login verification code to phone.
func (s *Service) SendOTP(ctx context.Context, phone, code string) error {
	return s.provider.SendOTP(ctx, phone, code)
}

// SendMessage sends a plain-text SMS to phone.
func (s *Service) SendMessage(ctx context.Context, phone, text string) error {
	return s.provider.SendMessage(ctx, phone, text)
}

// SendPattern sends a pre-approved template/pattern SMS to phone.
func (s *Service) SendPattern(ctx context.Context, phone, patternCode string, params []string) error {
	return s.provider.SendPattern(ctx, phone, patternCode, params)
}

// formatIranMobile ensures 10-digit normalized phones (e.g. "9123456789")
// are formatted with a leading zero ("09123456789") for Iranian SMS gateways.
func formatIranMobile(phone string) string {
	phone = strings.TrimSpace(phone)
	if len(phone) == 10 && strings.HasPrefix(phone, "9") {
		return "0" + phone
	}
	return phone
}
