package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMelipayamakBaseURL = "https://rest.payamak-panel.com/api/SendSMS"
	defaultMelipayamakTimeout = 10 * time.Second
)

// MelipayamakConfig holds credentials and endpoint settings for Melipayamak.
type MelipayamakConfig struct {
	Username  string
	Password  string
	From      string
	OTPBodyID string
	BaseURL   string
	Timeout   time.Duration
}

// MelipayamakAdapter sends SMS via Melipayamak's REST API.
type MelipayamakAdapter struct {
	cfg    MelipayamakConfig
	client *http.Client
}

// NewMelipayamakAdapter validates config and constructs a MelipayamakAdapter
// with an http.Client configured with a bounded timeout.
func NewMelipayamakAdapter(cfg MelipayamakConfig) (*MelipayamakAdapter, error) {
	if strings.TrimSpace(cfg.Username) == "" {
		return nil, errors.New("melipayamak: MELIPAYAMAK_USERNAME is required")
	}
	if strings.TrimSpace(cfg.Password) == "" {
		return nil, errors.New("melipayamak: MELIPAYAMAK_PASSWORD is required")
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = defaultMelipayamakBaseURL
	} else {
		cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultMelipayamakTimeout
	}

	return &MelipayamakAdapter{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}, nil
}

// Name implements Provider.
func (m *MelipayamakAdapter) Name() string {
	return "melipayamak"
}

// SendOTP sends the OTP code using BaseServiceNumber when MELIPAYAMAK_OTP_BODY_ID
// is configured, or falls back to SendSMS with MELIPAYAMAK_FROM.
func (m *MelipayamakAdapter) SendOTP(ctx context.Context, phone, code string) error {
	if m.cfg.OTPBodyID != "" {
		return m.SendPattern(ctx, phone, m.cfg.OTPBodyID, []string{code})
	}
	return m.SendMessage(ctx, phone, fmt.Sprintf("کد ورود شما به عمده‌راه: %s", code))
}

// SendMessage sends a standard SMS via Melipayamak's SendSMS endpoint.
func (m *MelipayamakAdapter) SendMessage(ctx context.Context, phone, text string) error {
	if strings.TrimSpace(m.cfg.From) == "" {
		return errors.New("melipayamak: MELIPAYAMAK_FROM is required for plain SMS")
	}

	payload := map[string]any{
		"username": m.cfg.Username,
		"password": m.cfg.Password,
		"to":       formatIranMobile(phone),
		"from":     m.cfg.From,
		"text":     text,
		"isFlash":  false,
	}
	return m.postJSON(ctx, m.cfg.BaseURL+"/SendSMS", payload)
}

// SendPattern sends a template/pattern SMS via Melipayamak's BaseServiceNumber endpoint.
func (m *MelipayamakAdapter) SendPattern(ctx context.Context, phone, patternCode string, params []string) error {
	bodyID, err := strconv.Atoi(strings.TrimSpace(patternCode))
	if err != nil || bodyID <= 0 {
		return fmt.Errorf("melipayamak: invalid pattern bodyId %q", patternCode)
	}

	payload := map[string]any{
		"username": m.cfg.Username,
		"password": m.cfg.Password,
		"text":     strings.Join(params, ";"),
		"to":       formatIranMobile(phone),
		"bodyId":   bodyID,
	}
	return m.postJSON(ctx, m.cfg.BaseURL+"/BaseServiceNumber", payload)
}

type melipayamakResponse struct {
	Value        string `json:"Value"`
	RetStatus    int    `json:"RetStatus"`
	StrRetStatus string `json:"StrRetStatus"`
}

func (m *MelipayamakAdapter) postJSON(ctx context.Context, endpoint string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("melipayamak: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("melipayamak: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := m.client.Do(req)
	if err != nil {
		return fmt.Errorf("melipayamak: send request: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("melipayamak: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("melipayamak: unexpected HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed melipayamakResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return fmt.Errorf("melipayamak: decode response: %w", err)
	}
	if parsed.RetStatus != 1 {
		return fmt.Errorf("melipayamak: gateway error (status=%d, message=%q, value=%q)",
			parsed.RetStatus, parsed.StrRetStatus, parsed.Value)
	}

	return nil
}
