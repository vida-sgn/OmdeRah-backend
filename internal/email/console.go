package email

import (
	"context"
	"log"
	"sync"
)

// SentEmail records an email captured by ConsoleAdapter for local dev and tests.
type SentEmail struct {
	To      string
	Subject string
	Body    string
}

// ConsoleAdapter logs emails instead of connecting to an SMTP server.
type ConsoleAdapter struct {
	mu   sync.Mutex
	sent []SentEmail
}

// NewConsoleAdapter creates a ConsoleAdapter.
func NewConsoleAdapter() *ConsoleAdapter {
	return &ConsoleAdapter{}
}

// Name implements Provider.
func (c *ConsoleAdapter) Name() string {
	return "console"
}

// Send logs the email details and records them in memory.
func (c *ConsoleAdapter) Send(_ context.Context, to, subject, body string) error {
	log.Printf("[EMAIL:console] To=%s Subject=%q Body=%s", to, subject, body)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, SentEmail{
		To:      to,
		Subject: subject,
		Body:    body,
	})
	return nil
}

// Sent returns a snapshot of all recorded emails.
func (c *ConsoleAdapter) Sent() []SentEmail {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]SentEmail, len(c.sent))
	copy(out, c.sent)
	return out
}
