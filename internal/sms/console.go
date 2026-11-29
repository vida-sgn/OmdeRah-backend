package sms

import (
	"context"
	"log"
	"strings"
	"sync"
)

// SentMessage records an SMS dispatched through ConsoleAdapter for inspection
// in development and automated tests.
type SentMessage struct {
	Kind        string
	Phone       string
	Text        string
	PatternCode string
	Params      []string
}

// ConsoleAdapter logs SMS messages locally instead of calling an external
// gateway. It is the default provider for development and tests.
type ConsoleAdapter struct {
	mu   sync.Mutex
	sent []SentMessage
}

// NewConsoleAdapter creates a ConsoleAdapter.
func NewConsoleAdapter() *ConsoleAdapter {
	return &ConsoleAdapter{}
}

// Name implements Provider.
func (c *ConsoleAdapter) Name() string {
	return "console"
}

// SendOTP logs the OTP code and records it in memory.
func (c *ConsoleAdapter) SendOTP(_ context.Context, phone, code string) error {
	formatted := formatIranMobile(phone)
	log.Printf("[SMS:console] OTP to %s: code=%s", formatted, code)

	c.record(SentMessage{
		Kind:  "otp",
		Phone: formatted,
		Text:  code,
	})
	return nil
}

// SendMessage logs a plain SMS and records it in memory.
func (c *ConsoleAdapter) SendMessage(_ context.Context, phone, text string) error {
	formatted := formatIranMobile(phone)
	log.Printf("[SMS:console] Message to %s: %s", formatted, text)

	c.record(SentMessage{
		Kind:  "message",
		Phone: formatted,
		Text:  text,
	})
	return nil
}

// SendPattern logs a pattern SMS and records it in memory.
func (c *ConsoleAdapter) SendPattern(_ context.Context, phone, patternCode string, params []string) error {
	formatted := formatIranMobile(phone)
	log.Printf("[SMS:console] Pattern %s to %s: params=[%s]", patternCode, formatted, strings.Join(params, ", "))

	copied := make([]string, len(params))
	copy(copied, params)
	c.record(SentMessage{
		Kind:        "pattern",
		Phone:       formatted,
		PatternCode: patternCode,
		Params:      copied,
	})
	return nil
}

// Sent returns a snapshot of all messages recorded by this adapter.
func (c *ConsoleAdapter) Sent() []SentMessage {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]SentMessage, len(c.sent))
	copy(out, c.sent)
	return out
}

func (c *ConsoleAdapter) record(msg SentMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, msg)
}
