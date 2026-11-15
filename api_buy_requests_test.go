package main

import (
	"fmt"
	"net/http"
	"testing"

	"omderah-backend/internal/db"
)

// TestCreateBuyRequest covers publishing a request from the dashboard card: the
// amount and destination are required and the status is derived server-side.
func TestCreateBuyRequest(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	res := ts.do(http.MethodPost, "/api/buyer/requests", buyer.token, map[string]any{
		"title":        "خرید ۱,۰۰۰ کیلوگرم برنج طارم هاشمی · تحویل در تهران",
		"amount_label": "۱,۰۰۰ کیلوگرم",
		"city":         "تهران",
		"is_urgent":    true,
	}).requireStatus(t, http.StatusCreated)

	var request db.BuyRequest
	res.decode(t, &request)

	requireEqual(t, "buyer", request.BuyerID, buyer.user.ID)
	requireEqual(t, "amount", request.AmountLabel, "۱,۰۰۰ کیلوگرم")
	requireEqual(t, "city", request.City, "تهران")
	requireEqual(t, "category defaults to empty", request.Category, "")
	requireEqual(t, "status", request.Status, db.BuyRequestStatusUrgent)
	requireEqual(t, "is_urgent", request.IsUrgent, true)
	requireEqual(t, "offers", request.OffersCount, int64(0))

	// Without the urgent flag the request waits for offers.
	res = ts.do(http.MethodPost, "/api/buyer/requests", buyer.token, map[string]any{
		"title":        "خرید کارتن پنج‌لایه",
		"amount_label": "۱۰,۰۰۰ عدد",
		"city":         "اصفهان",
	}).requireStatus(t, http.StatusCreated)

	var calm db.BuyRequest
	res.decode(t, &calm)

	requireEqual(t, "status", calm.Status, db.BuyRequestStatusReceiving)
	requireEqual(t, "is_urgent", calm.IsUrgent, false)
}

// TestCreateBuyRequestValidation covers the 400 of the publish card: nothing
// that is required may arrive empty.
func TestCreateBuyRequestValidation(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	res := ts.do(http.MethodPost, "/api/buyer/requests", buyer.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)

	fields := res.fieldErrors(t)
	for _, name := range []string{"title", "amount_label", "city"} {
		if fields[name] == "" {
			t.Errorf("field %q is not reported: %v", name, fields)
		}
	}

	// A short title and city keep their own messages.
	res = ts.do(http.MethodPost, "/api/buyer/requests", buyer.token, map[string]any{
		"title":        "ab",
		"amount_label": "۱ تن",
		"city":         "x",
	}).requireStatus(t, http.StatusBadRequest)

	fields = res.fieldErrors(t)
	requireEqual(t, "title", fields["title"], "must be at least 3 characters")
	requireEqual(t, "city", fields["city"], "must be at least 2 characters")
	if _, reported := fields["amount_label"]; reported {
		t.Errorf("amount_label is valid but was rejected: %v", fields)
	}
}

// TestBuyRequestsArePublic covers the home page list: no token, newest first.
func TestBuyRequestsPublicList(t *testing.T) {
	ts := newTestServer(t)

	envelope := decodeList[db.BuyRequest](t, ts.do(http.MethodGet, "/api/buy-requests", "", nil).
		requireStatus(t, http.StatusOK))

	requireEqual(t, "total", envelope.Total, 3)
	requireEqual(t, "first title", envelope.Items[0].Title, "خرید عمده برنج طارم ایرانی")
	requireEqual(t, "first offers", envelope.Items[0].OffersCount, int64(12))

	// A published request shows up first: it is the newest row.
	buyer := ts.freshBuyer()
	res := ts.do(http.MethodPost, "/api/buyer/requests", buyer.token, map[string]any{
		"title":        "خرید ۵۰۰ کیلوگرم عدس",
		"amount_label": "۵۰۰ کیلوگرم",
		"city":         "شیراز",
	}).requireStatus(t, http.StatusCreated)

	var created db.BuyRequest
	res.decode(t, &created)

	envelope = decodeList[db.BuyRequest](t, ts.do(http.MethodGet, "/api/buy-requests", "", nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 4)
	requireEqual(t, "newest id", envelope.Items[0].ID, created.ID)
}

// TestBuyRequestOwnership covers the owner-only detail route and the guards of
// the buyer area.
func TestBuyRequestOwnership(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	res := ts.do(http.MethodPost, "/api/buyer/requests", buyer.token, map[string]any{
		"title":        "خرید ۲ تن روغن آفتابگردان",
		"amount_label": "۲ تن",
		"city":         "تبریز",
	}).requireStatus(t, http.StatusCreated)

	var created db.BuyRequest
	res.decode(t, &created)

	// The owner reads its own request.
	var own db.BuyRequest
	ts.do(http.MethodGet, fmt.Sprintf("/api/buyer/requests/%d", created.ID), buyer.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &own)
	requireEqual(t, "id", own.ID, created.ID)

	// Its own list holds exactly that request.
	envelope := decodeList[db.BuyRequest](t, ts.do(http.MethodGet, "/api/buyer/requests", buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 1)

	// Another buyer may not read it; the seeded request 1 belongs to the seed
	// buyer, so a fresh account is refused as well.
	other := ts.freshBuyer()
	res = ts.do(http.MethodGet, fmt.Sprintf("/api/buyer/requests/%d", created.ID), other.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the buy request belongs to another account")

	res = ts.do(http.MethodGet, "/api/buyer/requests/1", other.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the buy request belongs to another account")

	// Without a token the route stays closed.
	res = ts.do(http.MethodGet, "/api/buyer/requests/1", "", nil).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	// A seller token may not use the buyer area at all.
	seller := ts.freshSeller()
	res = ts.do(http.MethodGet, "/api/buyer/requests", seller.token, nil).requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only buyer accounts can use the buyer area")

	// An unknown id is a 404, not a 403.
	res = ts.do(http.MethodGet, "/api/buyer/requests/999", buyer.token, nil).requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "buy request not found")
}
