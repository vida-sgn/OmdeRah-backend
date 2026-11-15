package main

import (
	"fmt"
	"net/http"
	"testing"

	"omderah-backend/internal/db"
)

// TestSellerDashboard covers the showcase blocks of the page plus the live
// counts of the caller.
func TestSellerDashboard(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	var dashboard sellerDashboardResponse
	ts.do(http.MethodGet, "/api/seller/dashboard", seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &dashboard)

	// The three blocks are the seeded ones, in page order.
	requireEqual(t, "stats", len(dashboard.Stats), 4)
	requireEqual(t, "first stat", dashboard.Stats[0].Key, "gross_sales")
	requireEqual(t, "first value", dashboard.Stats[0].Value, "۳٫۸۴")
	requireEqual(t, "chart points", len(dashboard.Chart), 5)
	requireEqual(t, "first day", dashboard.Chart[0].Day, "۱")
	requireEqual(t, "funnel steps", len(dashboard.Funnel), 3)
	requireEqual(t, "widest step", dashboard.Funnel[0].Width, 100)

	// The counts come from the database: two open threads of this seller, no
	// published product and the order of its legal entity.
	requireEqual(t, "open negotiations", dashboard.OpenNegotiations, 2)
	requireEqual(t, "total products", dashboard.TotalProducts, 0)
	requireEqual(t, "total orders", dashboard.TotalOrders, 1)

	// A fresh seller has no dossier, so it owns neither orders nor threads.
	fresh := ts.freshSeller()
	var empty sellerDashboardResponse
	ts.do(http.MethodGet, "/api/seller/dashboard", fresh.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &empty)
	requireEqual(t, "open negotiations", empty.OpenNegotiations, 0)
	requireEqual(t, "total orders", empty.TotalOrders, 0)
	requireEqual(t, "total products", empty.TotalProducts, 0)

	// The seller area is closed for buyers and for requests without a token.
	buyer := ts.freshBuyer()
	res := ts.do(http.MethodGet, "/api/seller/dashboard", buyer.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only seller accounts can use the seller area")

	res = ts.do(http.MethodGet, "/api/seller/dashboard", "", nil).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")
}

// TestCreateSellerProduct covers publishing a product from the dashboard modal:
// the supplier block comes from the caller's dossier.
func TestCreateSellerProduct(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	res := ts.do(http.MethodPost, "/api/seller/products", seller.token, sellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 1000,
		PriceFrom:     64000,
		Badge:         "کیفیت صادراتی",
		ImageURL:      "https://example.com/lentils.png",
	}).requireStatus(t, http.StatusCreated)

	var product db.Product
	res.decode(t, &product)

	requireEqual(t, "title", product.Title, "عدس سبز درشت")
	requireEqual(t, "supplier", product.SupplierName, "شالیکوبی خوشه طلایی")
	requireEqual(t, "supplier location", product.SupplierLocation, "مازندران · بابل")
	requireEqual(t, "province", product.Province, "مازندران")
	requireEqual(t, "min order", product.MinOrderValue, int64(1000))
	requireEqual(t, "min order label", product.MinOrderLabel, "۱,۰۰۰ کیلوگرم")
	requireEqual(t, "price", product.PriceFrom, int64(64000))
	requireEqual(t, "unit", product.Unit, sellerProductUnit)
	requireEqual(t, "badge", product.Badge, "کیفیت صادراتی")

	// A row published through the API is not shipped yet and has no ratings.
	requireEqual(t, "ready to ship", product.ReadyToShip, false)
	requireEqual(t, "rating", product.RatingValue, 0.0)

	if product.CreatedBy == nil {
		t.Fatal("created_by is empty")
	}
	requireEqual(t, "created by", *product.CreatedBy, seller.user.ID)

	// The product is published for everyone: the public detail route answers it.
	var public db.Product
	ts.do(http.MethodGet, fmt.Sprintf("/api/products/%d", product.ID), "", nil).
		requireStatus(t, http.StatusOK).
		decode(t, &public)
	requireEqual(t, "public title", public.Title, product.Title)

	// The dashboard and the seller list see it now.
	var dashboard sellerDashboardResponse
	ts.do(http.MethodGet, "/api/seller/dashboard", seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &dashboard)
	requireEqual(t, "total products", dashboard.TotalProducts, 1)

	envelope := decodeList[db.Product](t, ts.do(http.MethodGet, "/api/seller/products", seller.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 1)
	requireEqual(t, "newest id", envelope.Items[0].ID, product.ID)
}

// TestCreateSellerProductRejections covers the checks in front of the insert.
func TestCreateSellerProductRejections(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	res := ts.do(http.MethodPost, "/api/seller/products", seller.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)
	fields := res.fieldErrors(t)
	requireEqual(t, "title", fields["title"], "is required")
	requireEqual(t, "min_order_value", fields["min_order_value"], "must be a positive amount")
	requireEqual(t, "price_from", fields["price_from"], "must be a positive amount")

	// A seller that has not started the wizard owns no supplier block.
	unregistered := ts.freshSeller()
	res = ts.do(http.MethodPost, "/api/seller/products", unregistered.token, sellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 100,
		PriceFrom:     64000,
	}).requireStatus(t, http.StatusUnprocessableEntity)
	requireEqual(t, "error", res.errorMessage(t), "complete your supplier registration first")

	// The seller area is closed for buyers and for requests without a token.
	buyer := ts.freshBuyer()
	res = ts.do(http.MethodPost, "/api/seller/products", buyer.token, sellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 100,
		PriceFrom:     64000,
	}).requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only seller accounts can use the seller area")

	res = ts.do(http.MethodPost, "/api/seller/products", "", sellerProductPayload{
		Title:         "عدس سبز درشت",
		MinOrderValue: 100,
		PriceFrom:     64000,
	}).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	// A seller without a published product answers an empty page, not a 404.
	envelope := decodeList[db.Product](t, ts.do(http.MethodGet, "/api/seller/products", unregistered.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 0)
	requireEqual(t, "items", len(envelope.Items), 0)
}
