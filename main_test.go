package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"omderah-backend/internal/db"
)

// TestHealth covers the liveness probe the frontend and monitoring poll.
func TestHealth(t *testing.T) {
	ts := newTestServer(t)

	res := ts.do(http.MethodGet, "/health", "", nil).requireStatus(t, http.StatusOK)

	var body map[string]string
	res.decode(t, &body)

	requireEqual(t, "status field", body["status"], "ok")
	requireEqual(t, "Content-Type", res.header.Get("Content-Type"), "application/json; charset=utf-8")
}

// TestCategories covers the home page's category strip.
func TestCategories(t *testing.T) {
	ts := newTestServer(t)

	var categories []db.Category
	ts.do(http.MethodGet, "/api/categories", "", nil).
		requireStatus(t, http.StatusOK).
		decode(t, &categories)

	requireEqual(t, "count", len(categories), 8)
	requireEqual(t, "first slug", categories[0].Slug, "agriculture-food")
	requireEqual(t, "first title", categories[0].Title, "کشاورزی و غذایی")
	requireEqual(t, "first product count", categories[0].ProductCount, int64(23000))
}

// TestListEnvelope covers the pagination fields every list endpoint shares.
func TestListEnvelope(t *testing.T) {
	ts := newTestServer(t)

	t.Run("defaults", func(t *testing.T) {
		envelope := decodeList[db.Product](t, ts.do(http.MethodGet, "/api/products", "", nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, "total", envelope.Total, 9)
		requireEqual(t, "page", envelope.Page, 1)
		requireEqual(t, "per_page", envelope.PerPage, defaultPerPage)
		requireEqual(t, "total_pages", envelope.TotalPages, 1)
		requireEqual(t, "items", len(envelope.Items), 9)
	})

	t.Run("second page", func(t *testing.T) {
		path := queryPath("/api/products", url.Values{"page": {"2"}, "per_page": {"4"}})
		envelope := decodeList[db.Product](t, ts.do(http.MethodGet, path, "", nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, "total", envelope.Total, 9)
		requireEqual(t, "page", envelope.Page, 2)
		requireEqual(t, "per_page", envelope.PerPage, 4)
		requireEqual(t, "total_pages", envelope.TotalPages, 3)
		requireEqual(t, "items", len(envelope.Items), 4)
		requireEqual(t, "first id of page 2", envelope.Items[0].ID, int64(5))
	})

	t.Run("per_page is capped", func(t *testing.T) {
		path := queryPath("/api/products", url.Values{"per_page": {"500"}})
		envelope := decodeList[db.Product](t, ts.do(http.MethodGet, path, "", nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, "per_page", envelope.PerPage, maxPerPage)
		requireEqual(t, "total", envelope.Total, 9)
	})

	t.Run("invalid paging falls back to the defaults", func(t *testing.T) {
		path := queryPath("/api/products", url.Values{"page": {"0"}, "per_page": {"-3"}})
		envelope := decodeList[db.Product](t, ts.do(http.MethodGet, path, "", nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, "page", envelope.Page, 1)
		requireEqual(t, "per_page", envelope.PerPage, defaultPerPage)
	})

	t.Run("page past the end", func(t *testing.T) {
		path := queryPath("/api/products", url.Values{"page": {"9"}, "per_page": {"4"}})
		envelope := decodeList[db.Product](t, ts.do(http.MethodGet, path, "", nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, "items", len(envelope.Items), 0)
		requireEqual(t, "total", envelope.Total, 9)
		requireEqual(t, "total_pages", envelope.TotalPages, 3)
	})

	t.Run("suppliers", func(t *testing.T) {
		envelope := decodeList[db.Supplier](t, ts.do(http.MethodGet, "/api/suppliers", "", nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, "total", envelope.Total, 3)
		requireEqual(t, "per_page", envelope.PerPage, defaultPerPage)
		requireEqual(t, "total_pages", envelope.TotalPages, 1)
	})
}

// TestCORSPreflight covers the only origin the API echoes.
func TestCORSPreflight(t *testing.T) {
	ts := newTestServer(t)

	allowed := httptest.NewRequest(http.MethodOptions, "/api/products", nil)
	allowed.Header.Set("Origin", allowedOrigin)
	answer := ts.serve(allowed)

	requireEqual(t, "status", answer.status, http.StatusNoContent)
	requireEqual(t, "allow origin", answer.header.Get("Access-Control-Allow-Origin"), allowedOrigin)
	requireEqual(t, "allow methods", answer.header.Get("Access-Control-Allow-Methods"), "GET, POST, PATCH, DELETE, OPTIONS")
	requireEqual(t, "allow headers", answer.header.Get("Access-Control-Allow-Headers"), "Content-Type, Authorization")

	foreign := httptest.NewRequest(http.MethodOptions, "/api/products", nil)
	foreign.Header.Set("Origin", "http://example.com")
	answer = ts.serve(foreign)

	requireEqual(t, "status", answer.status, http.StatusNoContent)
	requireEqual(t, "allow origin", answer.header.Get("Access-Control-Allow-Origin"), "")
}
