package common

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

// FieldIssue names a rejected field and the reason; an empty Issue means the
// value is acceptable.
type FieldIssue struct {
	Name  string
	Issue string
}

// WriteValidation reports field-level validation failures as 400 Bad Request.
func WriteValidation(w http.ResponseWriter, fields map[string]string) {
	WriteJSON(w, http.StatusBadRequest, map[string]any{
		"error":  "validation failed",
		"fields": fields,
	})
}

// Collect keeps only the offending fields, so an empty result means the payload
// passed every rule.
func Collect(issues []FieldIssue) map[string]string {
	fields := make(map[string]string, len(issues))
	for _, issue := range issues {
		if issue.Issue != "" {
			fields[issue.Name] = issue.Issue
		}
	}

	return fields
}

// RequireNotEmpty rejects a blank or whitespace-only value.
func RequireNotEmpty(value string) string {
	if strings.TrimSpace(value) == "" {
		return "is required"
	}

	return ""
}

// RequireAtLeast rejects a value shorter than minRunes (rune based, so Persian
// names count as characters).
func RequireAtLeast(value string, minRunes int) string {
	if utf8.RuneCountInString(strings.TrimSpace(value)) < minRunes {
		return fmt.Sprintf("must be at least %d characters", minRunes)
	}

	return ""
}

// RequirePositiveAmount rejects a value that is not positive.
func RequirePositiveAmount(value int64) string {
	if value <= 0 {
		return "must be a positive amount"
	}

	return ""
}
