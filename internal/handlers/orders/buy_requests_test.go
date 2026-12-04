package orders_test

import (
	"fmt"
	"net/http"
	"omderah-backend/internal/handlers/testutil"
	"testing"

	"omderah-backend/internal/db"
)

// TestCreateBuyRequest covers publishing a request from the dashboard card: the
// amount and destination are required and the status is derived server-side.
func TestCreateBuyRequest(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	res := ts.Do(http.MethodPost, "/api/buyer/requests", buyer.Token, map[string]any{
		"title":        "خرید ۱,۰۰۰ کیلوگرم برنج طارم هاشمی · تحویل در تهران",
		"amount_label": "۱,۰۰۰ کیلوگرم",
		"city":         "تهران",
		"is_urgent":    true,
	}).RequireStatus(t, http.StatusCreated)

	var request db.BuyRequest
	res.Decode(t, &request)

	testutil.RequireEqual(t, "buyer", request.BuyerID, buyer.User.ID)
	testutil.RequireEqual(t, "amount", request.AmountLabel, "۱,۰۰۰ کیلوگرم")
	testutil.RequireEqual(t, "city", request.City, "تهران")
	testutil.RequireEqual(t, "category defaults to empty", request.Category, "")
	testutil.RequireEqual(t, "status", request.Status, db.BuyRequestStatusUrgent)
	testutil.RequireEqual(t, "is_urgent", request.IsUrgent, true)
	testutil.RequireEqual(t, "offers", request.OffersCount, int64(0))

	// Without the urgent flag the request waits for offers.
	res = ts.Do(http.MethodPost, "/api/buyer/requests", buyer.Token, map[string]any{
		"title":        "خرید کارتن پنج‌لایه",
		"amount_label": "۱۰,۰۰۰ عدد",
		"city":         "اصفهان",
	}).RequireStatus(t, http.StatusCreated)

	var calm db.BuyRequest
	res.Decode(t, &calm)

	testutil.RequireEqual(t, "status", calm.Status, db.BuyRequestStatusReceiving)
	testutil.RequireEqual(t, "is_urgent", calm.IsUrgent, false)
}

// TestCreateBuyRequestValidation covers the 400 of the publish card: nothing
// that is required may arrive empty.
func TestCreateBuyRequestValidation(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	res := ts.Do(http.MethodPost, "/api/buyer/requests", buyer.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)

	fields := res.FieldErrors(t)
	for _, name := range []string{"title", "amount_label", "city"} {
		if fields[name] == "" {
			t.Errorf("field %q is not reported: %v", name, fields)
		}
	}

	// A short title and city keep their own messages.
	res = ts.Do(http.MethodPost, "/api/buyer/requests", buyer.Token, map[string]any{
		"title":        "ab",
		"amount_label": "۱ تن",
		"city":         "x",
	}).RequireStatus(t, http.StatusBadRequest)

	fields = res.FieldErrors(t)
	testutil.RequireEqual(t, "title", fields["title"], "must be at least 3 characters")
	testutil.RequireEqual(t, "city", fields["city"], "must be at least 2 characters")
	if _, reported := fields["amount_label"]; reported {
		t.Errorf("amount_label is valid but was rejected: %v", fields)
	}
}

// TestBuyRequestsArePublic covers the home page list: no token, newest first.
func TestBuyRequestsPublicList(t *testing.T) {
	ts := testutil.NewTestServer(t)

	envelope := testutil.DecodeList[db.BuyRequest](t, ts.Do(http.MethodGet, "/api/buy-requests", "", nil).
		RequireStatus(t, http.StatusOK))

	testutil.RequireEqual(t, "total", envelope.Total, 3)
	testutil.RequireEqual(t, "first title", envelope.Items[0].Title, "خرید عمده برنج طارم ایرانی")
	testutil.RequireEqual(t, "first offers", envelope.Items[0].OffersCount, int64(12))

	// A published request shows up first: it is the newest row.
	buyer := ts.FreshBuyer()
	res := ts.Do(http.MethodPost, "/api/buyer/requests", buyer.Token, map[string]any{
		"title":        "خرید ۵۰۰ کیلوگرم عدس",
		"amount_label": "۵۰۰ کیلوگرم",
		"city":         "شیراز",
	}).RequireStatus(t, http.StatusCreated)

	var created db.BuyRequest
	res.Decode(t, &created)

	envelope = testutil.DecodeList[db.BuyRequest](t, ts.Do(http.MethodGet, "/api/buy-requests", "", nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 4)
	testutil.RequireEqual(t, "newest id", envelope.Items[0].ID, created.ID)
}

// TestBuyRequestOwnership covers the owner-only detail route and the guards of
// the buyer area.
func TestBuyRequestOwnership(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	res := ts.Do(http.MethodPost, "/api/buyer/requests", buyer.Token, map[string]any{
		"title":        "خرید ۲ تن روغن آفتابگردان",
		"amount_label": "۲ تن",
		"city":         "تبریز",
	}).RequireStatus(t, http.StatusCreated)

	var created db.BuyRequest
	res.Decode(t, &created)

	// The owner reads its own request.
	var own db.BuyRequest
	ts.Do(http.MethodGet, fmt.Sprintf("/api/buyer/requests/%d", created.ID), buyer.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &own)
	testutil.RequireEqual(t, "id", own.ID, created.ID)

	// Its own list holds exactly that request.
	envelope := testutil.DecodeList[db.BuyRequest](t, ts.Do(http.MethodGet, "/api/buyer/requests", buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 1)

	// Another buyer may not read it; the seeded request 1 belongs to the seed
	// buyer, so a fresh account is refused as well.
	other := ts.FreshBuyer()
	res = ts.Do(http.MethodGet, fmt.Sprintf("/api/buyer/requests/%d", created.ID), other.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the buy request belongs to another account")

	res = ts.Do(http.MethodGet, "/api/buyer/requests/1", other.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the buy request belongs to another account")

	// Without a token the route stays closed.
	res = ts.Do(http.MethodGet, "/api/buyer/requests/1", "", nil).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	// A seller token may not use the buyer area at all.
	seller := ts.FreshSeller()
	res = ts.Do(http.MethodGet, "/api/buyer/requests", seller.Token, nil).RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only buyer accounts can use the buyer area")

	// An unknown id is a 404, not a 403.
	res = ts.Do(http.MethodGet, "/api/buyer/requests/999", buyer.Token, nil).RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "buy request not found")
}
