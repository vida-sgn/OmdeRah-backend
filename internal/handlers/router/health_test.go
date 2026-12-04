package router_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"omderah-backend/internal/handlers/common"
	"omderah-backend/internal/handlers/testutil"
	"testing"

	"omderah-backend/internal/db"
)

// TestHealth covers the liveness probe the frontend and monitoring poll.
func TestHealth(t *testing.T) {
	ts := testutil.NewTestServer(t)

	res := ts.Do(http.MethodGet, "/health", "", nil).RequireStatus(t, http.StatusOK)

	var body map[string]string
	res.Decode(t, &body)

	testutil.RequireEqual(t, "status field", body["status"], "ok")
	testutil.RequireEqual(t, "Content-Type", res.Header.Get("Content-Type"), "application/json; charset=utf-8")
}

// TestCategories covers the home page's category strip.
func TestCategories(t *testing.T) {
	ts := testutil.NewTestServer(t)

	var categories []db.Category
	ts.Do(http.MethodGet, "/api/categories", "", nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &categories)

	testutil.RequireEqual(t, "count", len(categories), 8)
	testutil.RequireEqual(t, "first slug", categories[0].Slug, "agriculture-food")
	testutil.RequireEqual(t, "first title", categories[0].Title, "کشاورزی و غذایی")
	testutil.RequireEqual(t, "first product count", categories[0].ProductCount, int64(23000))
}

// TestListEnvelope covers the pagination fields every list endpoint shares.
func TestListEnvelope(t *testing.T) {
	ts := testutil.NewTestServer(t)

	t.Run("defaults", func(t *testing.T) {
		envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, "/api/products", "", nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, "total", envelope.Total, 9)
		testutil.RequireEqual(t, "page", envelope.Page, 1)
		testutil.RequireEqual(t, "per_page", envelope.PerPage, common.DefaultPerPage)
		testutil.RequireEqual(t, "total_pages", envelope.TotalPages, 1)
		testutil.RequireEqual(t, "items", len(envelope.Items), 9)
	})

	t.Run("second page", func(t *testing.T) {
		path := testutil.QueryPath("/api/products", url.Values{"page": {"2"}, "per_page": {"4"}})
		envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, path, "", nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, "total", envelope.Total, 9)
		testutil.RequireEqual(t, "page", envelope.Page, 2)
		testutil.RequireEqual(t, "per_page", envelope.PerPage, 4)
		testutil.RequireEqual(t, "total_pages", envelope.TotalPages, 3)
		testutil.RequireEqual(t, "items", len(envelope.Items), 4)
		testutil.RequireEqual(t, "first id of page 2", envelope.Items[0].ID, int64(5))
	})

	t.Run("per_page is capped", func(t *testing.T) {
		path := testutil.QueryPath("/api/products", url.Values{"per_page": {"500"}})
		envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, path, "", nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, "per_page", envelope.PerPage, common.MaxPerPage)
		testutil.RequireEqual(t, "total", envelope.Total, 9)
	})

	t.Run("invalid paging falls back to the defaults", func(t *testing.T) {
		path := testutil.QueryPath("/api/products", url.Values{"page": {"0"}, "per_page": {"-3"}})
		envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, path, "", nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, "page", envelope.Page, 1)
		testutil.RequireEqual(t, "per_page", envelope.PerPage, common.DefaultPerPage)
	})

	t.Run("page past the end", func(t *testing.T) {
		path := testutil.QueryPath("/api/products", url.Values{"page": {"9"}, "per_page": {"4"}})
		envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, path, "", nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, "items", len(envelope.Items), 0)
		testutil.RequireEqual(t, "total", envelope.Total, 9)
		testutil.RequireEqual(t, "total_pages", envelope.TotalPages, 3)
	})

	t.Run("suppliers", func(t *testing.T) {
		envelope := testutil.DecodeList[db.Supplier](t, ts.Do(http.MethodGet, "/api/suppliers", "", nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, "total", envelope.Total, 3)
		testutil.RequireEqual(t, "per_page", envelope.PerPage, common.DefaultPerPage)
		testutil.RequireEqual(t, "total_pages", envelope.TotalPages, 1)
	})
}

// TestCORSPreflight covers the only origin the API echoes.
func TestCORSPreflight(t *testing.T) {
	ts := testutil.NewTestServer(t)

	allowed := httptest.NewRequest(http.MethodOptions, "/api/products", nil)
	allowed.Header.Set("Origin", common.AllowedOrigin)
	answer := ts.Serve(allowed)

	testutil.RequireEqual(t, "status", answer.Status, http.StatusNoContent)
	testutil.RequireEqual(t, "allow origin", answer.Header.Get("Access-Control-Allow-Origin"), common.AllowedOrigin)
	testutil.RequireEqual(t, "allow methods", answer.Header.Get("Access-Control-Allow-Methods"), "GET, POST, PATCH, DELETE, OPTIONS")
	testutil.RequireEqual(t, "allow headers", answer.Header.Get("Access-Control-Allow-Headers"), "Content-Type, Authorization")

	foreign := httptest.NewRequest(http.MethodOptions, "/api/products", nil)
	foreign.Header.Set("Origin", "http://example.com")
	answer = ts.Serve(foreign)

	testutil.RequireEqual(t, "status", answer.Status, http.StatusNoContent)
	testutil.RequireEqual(t, "allow origin", answer.Header.Get("Access-Control-Allow-Origin"), "")
}
