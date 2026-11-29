package email

import (
	"context"
	"strings"
	"testing"
)

func TestNewFromEnvFactory(t *testing.T) {
	t.Run("defaults to console", func(t *testing.T) {
		t.Setenv("EMAIL_PROVIDER", "")
		svc, err := NewFromEnv()
		if err != nil {
			t.Fatalf("NewFromEnv() error = %v", err)
		}
		if svc.ProviderName() != "console" {
			t.Fatalf("ProviderName() = %q, want console", svc.ProviderName())
		}
		if !svc.IsDev() {
			t.Fatal("IsDev() = false, want true")
		}
	})

	t.Run("smtp requires host and from", func(t *testing.T) {
		t.Setenv("EMAIL_PROVIDER", "smtp")
		t.Setenv("SMTP_HOST", "")
		t.Setenv("SMTP_FROM", "")

		if _, err := NewFromEnv(); err == nil {
			t.Fatal("NewFromEnv() expected error when SMTP settings are missing")
		}
	})

	t.Run("smtp invalid port returns error", func(t *testing.T) {
		t.Setenv("EMAIL_PROVIDER", "smtp")
		t.Setenv("SMTP_HOST", "smtp.example.com")
		t.Setenv("SMTP_PORT", "not-a-port")
		t.Setenv("SMTP_FROM", "no-reply@omderah.ir")

		if _, err := NewFromEnv(); err == nil {
			t.Fatal("NewFromEnv() expected error for invalid SMTP_PORT")
		}
	})

	t.Run("smtp succeeds with valid config", func(t *testing.T) {
		t.Setenv("EMAIL_PROVIDER", "smtp")
		t.Setenv("SMTP_HOST", "smtp.example.com")
		t.Setenv("SMTP_PORT", "587")
		t.Setenv("SMTP_USER", "apikey")
		t.Setenv("SMTP_PASS", "secret")
		t.Setenv("SMTP_FROM", "no-reply@omderah.ir")

		svc, err := NewFromEnv()
		if err != nil {
			t.Fatalf("NewFromEnv() error = %v", err)
		}
		if svc.ProviderName() != "smtp" {
			t.Fatalf("ProviderName() = %q, want smtp", svc.ProviderName())
		}
		if svc.IsDev() {
			t.Fatal("IsDev() = true, want false for smtp")
		}
	})

	t.Run("unsupported provider returns error", func(t *testing.T) {
		t.Setenv("EMAIL_PROVIDER", "postmark")
		if _, err := NewFromEnv(); err == nil {
			t.Fatal("NewFromEnv() expected error for unsupported provider")
		}
	})
}

func TestConsoleAdapterRecordsEmails(t *testing.T) {
	adapter := NewConsoleAdapter()
	svc := NewService(adapter)

	if err := svc.Send(context.Background(), "buyer@example.com", "Verify Email", "Token: abc123"); err != nil {
		t.Fatalf("Send error = %v", err)
	}

	sent := adapter.Sent()
	if len(sent) != 1 {
		t.Fatalf("len(Sent()) = %d, want 1", len(sent))
	}
	if sent[0].To != "buyer@example.com" || sent[0].Subject != "Verify Email" || sent[0].Body != "Token: abc123" {
		t.Fatalf("unexpected email record: %+v", sent[0])
	}
}

func TestBuildMessageSanitizesHeaders(t *testing.T) {
	msg := buildMessage("no-reply@omderah.ir\r\nBcc: evil@example.com", "user@example.com", "Reset\nPassword", "Click link")
	if strings.Contains(msg, "\nBcc:") || strings.Contains(msg, "\rBcc:") {
		t.Fatalf("header injection not stripped: %q", msg)
	}
	if !strings.Contains(msg, "Subject: ResetPassword\r\n") {
		t.Fatalf("unexpected subject header in %q", msg)
	}
}
