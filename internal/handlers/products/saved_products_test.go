package products_test

import (
	"net/http"
	"net/url"
	"omderah-backend/internal/handlers/products"
	"omderah-backend/internal/handlers/testutil"
	"testing"

	"omderah-backend/internal/db"
)

// listSavedProducts requests one page of a buyer's bookmarks.
func listSavedProducts(t *testing.T, ts *testutil.TestServer, token string, values url.Values) testutil.ListEnvelope[db.SavedProduct] {
	t.Helper()

	path := testutil.QueryPath("/api/buyer/saved-products", values)

	return testutil.DecodeList[db.SavedProduct](t, ts.Do(http.MethodGet, path, token, nil).
		RequireStatus(t, http.StatusOK))
}

// TestSavedProducts covers the bookmark of the product page end to end: save,
// reject the duplicate, list it and unsave it again.
func TestSavedProducts(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()

	testutil.RequireEqual(t, "empty list", listSavedProducts(t, ts, buyer.Token, nil).Total, 0)

	var saved db.SavedProduct
	ts.Do(http.MethodPost, "/api/buyer/saved-products", buyer.Token,
		products.SavedProductPayload{ProductID: 7}).
		RequireStatus(t, http.StatusCreated).
		Decode(t, &saved)
	testutil.RequireEqual(t, "saved id", saved.ID, int64(7))
	testutil.RequireEqual(t, "saved title", saved.Title, "پسته اکبری صادراتی")
	testutil.RequireEqual(t, "saved category", saved.Category, db.CategoryAgriculture)
	if saved.SavedAt <= 0 {
		t.Errorf("saved_at = %d, want a unix timestamp", saved.SavedAt)
	}

	// A second save of the same pair is a conflict, not a duplicate row.
	res := ts.Do(http.MethodPost, "/api/buyer/saved-products", buyer.Token,
		products.SavedProductPayload{ProductID: 7}).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the product is already saved")

	// Saves are per account: a fresh buyer starts with an empty list.
	other := ts.FreshBuyer()
	testutil.RequireEqual(t, "other buyer list", listSavedProducts(t, ts, other.Token, nil).Total, 0)

	// The bookmark survives a reload of the list, newest first.
	ts.Do(http.MethodPost, "/api/buyer/saved-products", buyer.Token,
		products.SavedProductPayload{ProductID: 1}).
		RequireStatus(t, http.StatusCreated)

	envelope := listSavedProducts(t, ts, buyer.Token, nil)
	testutil.RequireEqual(t, "total", envelope.Total, 2)
	testutil.RequireEqual(t, "newest first", envelope.Items[0].ID, int64(1))
	testutil.RequireEqual(t, "then the older one", envelope.Items[1].ID, int64(7))

	// The page window works like the other lists.
	envelope = listSavedProducts(t, ts, buyer.Token, url.Values{"per_page": {"1"}, "page": {"2"}})
	testutil.RequireEqual(t, "page total", envelope.Total, 2)
	testutil.RequireEqual(t, "page items", len(envelope.Items), 1)
	testutil.RequireEqual(t, "second page", envelope.Items[0].ID, int64(7))

	// Unsave removes exactly one row; a second attempt is a 404.
	ts.Do(http.MethodDelete, "/api/buyer/saved-products/7", buyer.Token, nil).
		RequireStatus(t, http.StatusNoContent)

	res = ts.Do(http.MethodDelete, "/api/buyer/saved-products/7", buyer.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the product is not saved")

	testutil.RequireEqual(t, "after unsave", listSavedProducts(t, ts, buyer.Token, nil).Total, 1)

	// A product that does not exist can not be saved.
	res = ts.Do(http.MethodPost, "/api/buyer/saved-products", buyer.Token,
		products.SavedProductPayload{ProductID: 999}).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "product not found")

	// A missing or non-positive product id is a validation error.
	fields := ts.Do(http.MethodPost, "/api/buyer/saved-products", buyer.Token,
		products.SavedProductPayload{}).RequireStatus(t, http.StatusBadRequest).FieldErrors(t)
	testutil.RequireEqual(t, "product_id issue", fields["product_id"], "is required")

	res = ts.Do(http.MethodDelete, "/api/buyer/saved-products/abc", buyer.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid product id")
}

// TestSavedProductsGuards covers the access rules of the three routes.
func TestSavedProductsGuards(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	for _, request := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/buyer/saved-products", nil},
		{http.MethodPost, "/api/buyer/saved-products", products.SavedProductPayload{ProductID: 1}},
		{http.MethodDelete, "/api/buyer/saved-products/1", nil},
	} {
		res := ts.Do(request.method, request.path, "", request.body).
			RequireStatus(t, http.StatusUnauthorized)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

		res = ts.Do(request.method, request.path, seller.Token, request.body).
			RequireStatus(t, http.StatusForbidden)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only buyer accounts can use the buyer area")
	}
}
