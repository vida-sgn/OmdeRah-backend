package sms

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewFromEnvFactory(t *testing.T) {
	t.Run("defaults to console", func(t *testing.T) {
		t.Setenv("SMS_PROVIDER", "")
		svc, err := NewFromEnv()
		if err != nil {
			t.Fatalf("NewFromEnv() error = %v", err)
		}
		if svc.ProviderName() != "console" {
			t.Fatalf("ProviderName() = %q, want console", svc.ProviderName())
		}
		if !svc.IsDev() {
			t.Fatal("IsDev() = false, want true for console")
		}
	})

	t.Run("mock aliases console", func(t *testing.T) {
		t.Setenv("SMS_PROVIDER", "mock")
		svc, err := NewFromEnv()
		if err != nil {
			t.Fatalf("NewFromEnv() error = %v", err)
		}
		if svc.ProviderName() != "console" {
			t.Fatalf("ProviderName() = %q, want console", svc.ProviderName())
		}
	})

	t.Run("melipayamak requires credentials", func(t *testing.T) {
		t.Setenv("SMS_PROVIDER", "melipayamak")
		t.Setenv("MELIPAYAMAK_USERNAME", "")
		t.Setenv("MELIPAYAMAK_PASSWORD", "")

		if _, err := NewFromEnv(); err == nil {
			t.Fatal("NewFromEnv() expected error when melipayamak credentials are missing")
		}
	})

	t.Run("melipayamak succeeds with credentials", func(t *testing.T) {
		t.Setenv("SMS_PROVIDER", "melipayamak")
		t.Setenv("MELIPAYAMAK_USERNAME", "user1")
		t.Setenv("MELIPAYAMAK_PASSWORD", "pass1")
		t.Setenv("MELIPAYAMAK_FROM", "50004000")
		t.Setenv("MELIPAYAMAK_OTP_BODY_ID", "123456")

		svc, err := NewFromEnv()
		if err != nil {
			t.Fatalf("NewFromEnv() error = %v", err)
		}
		if svc.ProviderName() != "melipayamak" {
			t.Fatalf("ProviderName() = %q, want melipayamak", svc.ProviderName())
		}
		if svc.IsDev() {
			t.Fatal("IsDev() = true, want false for melipayamak")
		}
	})

	t.Run("unsupported provider returns error", func(t *testing.T) {
		t.Setenv("SMS_PROVIDER", "unknown-gateway")
		if _, err := NewFromEnv(); err == nil {
			t.Fatal("NewFromEnv() expected error for unsupported provider")
		}
	})
}

func TestConsoleAdapterRecordsMessages(t *testing.T) {
	adapter := NewConsoleAdapter()
	svc := NewService(adapter)

	ctx := context.Background()
	if err := svc.SendOTP(ctx, "9123456789", "4821"); err != nil {
		t.Fatalf("SendOTP error = %v", err)
	}
	if err := svc.SendMessage(ctx, "09123456789", "hello"); err != nil {
		t.Fatalf("SendMessage error = %v", err)
	}
	if err := svc.SendPattern(ctx, "9123456789", "9911", []string{"a", "b"}); err != nil {
		t.Fatalf("SendPattern error = %v", err)
	}

	sent := adapter.Sent()
	if len(sent) != 3 {
		t.Fatalf("len(Sent()) = %d, want 3", len(sent))
	}
	if sent[0].Kind != "otp" || sent[0].Phone != "09123456789" || sent[0].Text != "4821" {
		t.Fatalf("unexpected OTP record: %+v", sent[0])
	}
	if sent[1].Kind != "message" || sent[1].Text != "hello" {
		t.Fatalf("unexpected message record: %+v", sent[1])
	}
	if sent[2].Kind != "pattern" || sent[2].PatternCode != "9911" || len(sent[2].Params) != 2 {
		t.Fatalf("unexpected pattern record: %+v", sent[2])
	}
}

func TestMelipayamakAdapterSendOTPPattern(t *testing.T) {
	var gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Value":"123456789","RetStatus":1,"StrRetStatus":"Ok"}`))
	}))
	defer srv.Close()

	adapter, err := NewMelipayamakAdapter(MelipayamakConfig{
		Username:  "demo-user",
		Password:  "demo-pass",
		OTPBodyID: "778899",
		BaseURL:   srv.URL,
		Timeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewMelipayamakAdapter error = %v", err)
	}

	if adapter.client.Timeout != 10*time.Second {
		t.Fatalf("client timeout = %v, want 10s", adapter.client.Timeout)
	}

	if err := adapter.SendOTP(context.Background(), "9123456789", "4321"); err != nil {
		t.Fatalf("SendOTP error = %v", err)
	}

	if gotPath != "/BaseServiceNumber" {
		t.Fatalf("path = %q, want /BaseServiceNumber", gotPath)
	}
	if gotBody["to"] != "09123456789" {
		t.Fatalf("to = %v, want 09123456789", gotBody["to"])
	}
	if gotBody["text"] != "4321" {
		t.Fatalf("text = %v, want 4321", gotBody["text"])
	}
	if gotBody["bodyId"] != float64(778899) {
		t.Fatalf("bodyId = %v, want 778899", gotBody["bodyId"])
	}
}

func TestMelipayamakAdapterSendMessageAndErrorHandling(t *testing.T) {
	t.Run("SendMessage posts to SendSMS", func(t *testing.T) {
		var gotPath string
		var gotBody map[string]any

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Value":"9988","RetStatus":1,"StrRetStatus":"Ok"}`))
		}))
		defer srv.Close()

		adapter, err := NewMelipayamakAdapter(MelipayamakConfig{
			Username: "demo-user",
			Password: "demo-pass",
			From:     "50004000",
			BaseURL:  srv.URL,
		})
		if err != nil {
			t.Fatalf("NewMelipayamakAdapter error = %v", err)
		}

		if err := adapter.SendMessage(context.Background(), "9123456789", "order confirmed"); err != nil {
			t.Fatalf("SendMessage error = %v", err)
		}

		if gotPath != "/SendSMS" {
			t.Fatalf("path = %q, want /SendSMS", gotPath)
		}
		if gotBody["from"] != "50004000" || gotBody["to"] != "09123456789" || gotBody["text"] != "order confirmed" {
			t.Fatalf("unexpected payload: %+v", gotBody)
		}
	})

	t.Run("gateway non-1 RetStatus returns error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Value":"","RetStatus":0,"StrRetStatus":"InvalidCredentials"}`))
		}))
		defer srv.Close()

		adapter, err := NewMelipayamakAdapter(MelipayamakConfig{
			Username: "demo-user",
			Password: "wrong",
			From:     "50004000",
			BaseURL:  srv.URL,
		})
		if err != nil {
			t.Fatalf("NewMelipayamakAdapter error = %v", err)
		}

		err = adapter.SendMessage(context.Background(), "9123456789", "test")
		if err == nil || !strings.Contains(err.Error(), "InvalidCredentials") {
			t.Fatalf("expected gateway error containing InvalidCredentials, got %v", err)
		}
	})
}
