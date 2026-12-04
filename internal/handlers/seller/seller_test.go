package seller_test

import (
	"fmt"
	"net/http"
	sellerhandler "omderah-backend/internal/handlers/seller"
	"omderah-backend/internal/handlers/testutil"
	"testing"

	"omderah-backend/internal/db"
)

// TestSellerDashboard covers the showcase blocks of the page plus the live
// counts of the caller.
func TestSellerDashboard(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	var dashboard sellerhandler.SellerDashboardResponse
	ts.Do(http.MethodGet, "/api/seller/dashboard", seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &dashboard)

	// The three blocks are the seeded ones, in page order.
	testutil.RequireEqual(t, "stats", len(dashboard.Stats), 4)
	testutil.RequireEqual(t, "first stat", dashboard.Stats[0].Key, "gross_sales")
	testutil.RequireEqual(t, "first value", dashboard.Stats[0].Value, "۳٫۸۴")
	testutil.RequireEqual(t, "chart points", len(dashboard.Chart), 5)
	testutil.RequireEqual(t, "first day", dashboard.Chart[0].Day, "۱")
	testutil.RequireEqual(t, "funnel steps", len(dashboard.Funnel), 3)
	testutil.RequireEqual(t, "widest step", dashboard.Funnel[0].Width, 100)

	// The counts come from the database: two open threads of this seller, no
	// published product and the order of its legal entity.
	testutil.RequireEqual(t, "open negotiations", dashboard.OpenNegotiations, 2)
	testutil.RequireEqual(t, "total products", dashboard.TotalProducts, 0)
	testutil.RequireEqual(t, "total orders", dashboard.TotalOrders, 1)

	// A fresh seller has no dossier, so it owns neither orders nor threads.
	fresh := ts.FreshSeller()
	var empty sellerhandler.SellerDashboardResponse
	ts.Do(http.MethodGet, "/api/seller/dashboard", fresh.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &empty)
	testutil.RequireEqual(t, "open negotiations", empty.OpenNegotiations, 0)
	testutil.RequireEqual(t, "total orders", empty.TotalOrders, 0)
	testutil.RequireEqual(t, "total products", empty.TotalProducts, 0)

	// The seller area is closed for buyers and for requests without a token.
	buyer := ts.FreshBuyer()
	res := ts.Do(http.MethodGet, "/api/seller/dashboard", buyer.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts can use the seller area")

	res = ts.Do(http.MethodGet, "/api/seller/dashboard", "", nil).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")
}

// TestCreateSellerProduct covers publishing a product from the dashboard modal:
// the supplier block comes from the caller's dossier.
func TestCreateSellerProduct(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	res := ts.Do(http.MethodPost, "/api/seller/products", seller.Token, sellerhandler.SellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 1000,
		PriceFrom:     64000,
		Badge:         "کیفیت صادراتی",
		ImageURL:      "https://example.com/lentils.png",
	}).RequireStatus(t, http.StatusCreated)

	var product db.Product
	res.Decode(t, &product)

	testutil.RequireEqual(t, "title", product.Title, "عدس سبز درشت")
	testutil.RequireEqual(t, "supplier", product.SupplierName, "شالیکوبی خوشه طلایی")
	testutil.RequireEqual(t, "supplier location", product.SupplierLocation, "مازندران · بابل")
	testutil.RequireEqual(t, "province", product.Province, "مازندران")
	testutil.RequireEqual(t, "min order", product.MinOrderValue, int64(1000))
	testutil.RequireEqual(t, "min order label", product.MinOrderLabel, "۱,۰۰۰ کیلوگرم")
	testutil.RequireEqual(t, "price", product.PriceFrom, int64(64000))
	testutil.RequireEqual(t, "unit", product.Unit, sellerhandler.SellerProductUnit)
	testutil.RequireEqual(t, "badge", product.Badge, "کیفیت صادراتی")

	// A row published through the API is not shipped yet and has no ratings.
	testutil.RequireEqual(t, "ready to ship", product.ReadyToShip, false)
	testutil.RequireEqual(t, "rating", product.RatingValue, 0.0)

	if product.CreatedBy == nil {
		t.Fatal("created_by is empty")
	}
	testutil.RequireEqual(t, "created by", *product.CreatedBy, seller.User.ID)

	// The product is published for everyone: the public detail route answers it.
	var public db.Product
	ts.Do(http.MethodGet, fmt.Sprintf("/api/products/%d", product.ID), "", nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &public)
	testutil.RequireEqual(t, "public title", public.Title, product.Title)

	// The dashboard and the seller list see it now.
	var dashboard sellerhandler.SellerDashboardResponse
	ts.Do(http.MethodGet, "/api/seller/dashboard", seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &dashboard)
	testutil.RequireEqual(t, "total products", dashboard.TotalProducts, 1)

	envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, "/api/seller/products", seller.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 1)
	testutil.RequireEqual(t, "newest id", envelope.Items[0].ID, product.ID)
}

// TestCreateSellerProductRejections covers the checks in front of the insert.
func TestCreateSellerProductRejections(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	res := ts.Do(http.MethodPost, "/api/seller/products", seller.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)
	fields := res.FieldErrors(t)
	testutil.RequireEqual(t, "title", fields["title"], "is required")
	testutil.RequireEqual(t, "min_order_value", fields["min_order_value"], "must be a positive amount")
	testutil.RequireEqual(t, "price_from", fields["price_from"], "must be a positive amount")

	// A seller that has not started the wizard owns no supplier block.
	unregistered := ts.FreshSeller()
	res = ts.Do(http.MethodPost, "/api/seller/products", unregistered.Token, sellerhandler.SellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 100,
		PriceFrom:     64000,
	}).RequireStatus(t, http.StatusUnprocessableEntity)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "complete your supplier registration first")

	// The seller area is closed for buyers and for requests without a token.
	buyer := ts.FreshBuyer()
	res = ts.Do(http.MethodPost, "/api/seller/products", buyer.Token, sellerhandler.SellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 100,
		PriceFrom:     64000,
	}).RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts can use the seller area")

	res = ts.Do(http.MethodPost, "/api/seller/products", "", sellerhandler.SellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 100,
		PriceFrom:     64000,
	}).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	// A seller without a published product answers an empty page, not a 404.
	envelope := testutil.DecodeList[db.Product](t, ts.Do(http.MethodGet, "/api/seller/products", unregistered.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 0)
	testutil.RequireEqual(t, "items", len(envelope.Items), 0)
}
