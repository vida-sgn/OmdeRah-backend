package main

import (
	"net/http"
	"net/url"
	"testing"

	"omderah-backend/internal/db"
)

// listSavedProducts requests one page of a buyer's bookmarks.
func listSavedProducts(t *testing.T, ts *testServer, token string, values url.Values) listEnvelope[db.SavedProduct] {
	t.Helper()

	path := queryPath("/api/buyer/saved-products", values)

	return decodeList[db.SavedProduct](t, ts.do(http.MethodGet, path, token, nil).
		requireStatus(t, http.StatusOK))
}

// TestSavedProducts covers the bookmark of the product page end to end: save,
// reject the duplicate, list it and unsave it again.
func TestSavedProducts(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()

	requireEqual(t, "empty list", listSavedProducts(t, ts, buyer.token, nil).Total, 0)

	var saved db.SavedProduct
	ts.do(http.MethodPost, "/api/buyer/saved-products", buyer.token,
		savedProductPayload{ProductID: 7}).
		requireStatus(t, http.StatusCreated).
		decode(t, &saved)
	requireEqual(t, "saved id", saved.ID, int64(7))
	requireEqual(t, "saved title", saved.Title, "پسته اکبری صادراتی")
	requireEqual(t, "saved category", saved.Category, db.CategoryAgriculture)
	if saved.SavedAt <= 0 {
		t.Errorf("saved_at = %d, want a unix timestamp", saved.SavedAt)
	}

	// A second save of the same pair is a conflict, not a duplicate row.
	res := ts.do(http.MethodPost, "/api/buyer/saved-products", buyer.token,
		savedProductPayload{ProductID: 7}).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "the product is already saved")

	// Saves are per account: a fresh buyer starts with an empty list.
	other := ts.freshBuyer()
	requireEqual(t, "other buyer list", listSavedProducts(t, ts, other.token, nil).Total, 0)

	// The bookmark survives a reload of the list, newest first.
	ts.do(http.MethodPost, "/api/buyer/saved-products", buyer.token,
		savedProductPayload{ProductID: 1}).
		requireStatus(t, http.StatusCreated)

	envelope := listSavedProducts(t, ts, buyer.token, nil)
	requireEqual(t, "total", envelope.Total, 2)
	requireEqual(t, "newest first", envelope.Items[0].ID, int64(1))
	requireEqual(t, "then the older one", envelope.Items[1].ID, int64(7))

	// The page window works like the other lists.
	envelope = listSavedProducts(t, ts, buyer.token, url.Values{"per_page": {"1"}, "page": {"2"}})
	requireEqual(t, "page total", envelope.Total, 2)
	requireEqual(t, "page items", len(envelope.Items), 1)
	requireEqual(t, "second page", envelope.Items[0].ID, int64(7))

	// Unsave removes exactly one row; a second attempt is a 404.
	ts.do(http.MethodDelete, "/api/buyer/saved-products/7", buyer.token, nil).
		requireStatus(t, http.StatusNoContent)

	res = ts.do(http.MethodDelete, "/api/buyer/saved-products/7", buyer.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "the product is not saved")

	requireEqual(t, "after unsave", listSavedProducts(t, ts, buyer.token, nil).Total, 1)

	// A product that does not exist can not be saved.
	res = ts.do(http.MethodPost, "/api/buyer/saved-products", buyer.token,
		savedProductPayload{ProductID: 999}).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "product not found")

	// A missing or non-positive product id is a validation error.
	fields := ts.do(http.MethodPost, "/api/buyer/saved-products", buyer.token,
		savedProductPayload{}).requireStatus(t, http.StatusBadRequest).fieldErrors(t)
	requireEqual(t, "product_id issue", fields["product_id"], "is required")

	res = ts.do(http.MethodDelete, "/api/buyer/saved-products/abc", buyer.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid product id")
}

// TestSavedProductsGuards covers the access rules of the three routes.
func TestSavedProductsGuards(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	for _, request := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/buyer/saved-products", nil},
		{http.MethodPost, "/api/buyer/saved-products", savedProductPayload{ProductID: 1}},
		{http.MethodDelete, "/api/buyer/saved-products/1", nil},
	} {
		res := ts.do(request.method, request.path, "", request.body).
			requireStatus(t, http.StatusUnauthorized)
		requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

		res = ts.do(request.method, request.path, seller.token, request.body).
			requireStatus(t, http.StatusForbidden)
		requireEqual(t, "error", res.errorMessage(t), "only buyer accounts can use the buyer area")
	}
}
