package orders_test

import (
	"fmt"
	"net/http"
	"net/url"
	"omderah-backend/internal/handlers/orders"
	"omderah-backend/internal/handlers/testutil"
	"slices"
	"testing"

	"omderah-backend/internal/db"
)

// TestCreateOrderFromAgreedNegotiation covers placing the order of the seeded
// agreed thread: the server copies every money field of the deal and continues
// the order number sequence.
func TestCreateOrderFromAgreedNegotiation(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()

	res := ts.Do(http.MethodPost, "/api/buyer/orders", buyer.Token,
		orders.BuyerOrderPayload{NegotiationID: 2}).
		RequireStatus(t, http.StatusCreated)

	var order db.Order
	res.Decode(t, &order)

	testutil.RequireEqual(t, "order number", order.OrderNumber, "1405-0843")
	testutil.RequireEqual(t, "buyer", order.BuyerID, buyer.User.ID)
	testutil.RequireEqual(t, "status", order.Status, db.OrderProducing)
	testutil.RequireEqual(t, "product title", order.ProductTitle, "پسته اکبری صادراتی")
	testutil.RequireEqual(t, "unit price", order.UnitPrice, int64(820000))
	testutil.RequireEqual(t, "total price", order.TotalPrice, int64(84000000))
	testutil.RequireEqual(t, "quantity", order.QuantityLabel, "۱۰۰ کیلوگرم")
	testutil.RequireEqual(t, "supplier", order.SupplierName, "خشکبار سبز کرمان")
	testutil.RequireEqual(t, "supplier location", order.SupplierLocation, "کرمان")

	if order.NegotiationID == nil || *order.NegotiationID != 2 {
		t.Fatalf("negotiation_id = %v, want 2", order.NegotiationID)
	}
	if order.ProductID == nil || *order.ProductID != 7 {
		t.Fatalf("product_id = %v, want 7", order.ProductID)
	}

	// The thread now points back at its order, which is what the chat page
	// reads to print the order number and stage.
	detail := negotiationDetail(t, ts, buyer.Token, "buyer", 2)
	if detail.Order == nil {
		t.Fatal("negotiation detail carries no order")
	}
	testutil.RequireEqual(t, "order number of the thread", detail.Order.OrderNumber, "1405-0843")

	// A thread owns at most one order.
	res = ts.Do(http.MethodPost, "/api/buyer/orders", buyer.Token,
		orders.BuyerOrderPayload{NegotiationID: 2}).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "an order already exists for this negotiation")
}

// TestCreateOrderRejections covers the checks in front of the insert.
func TestCreateOrderRejections(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()

	res := ts.Do(http.MethodPost, "/api/buyer/orders", buyer.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "negotiation_id", res.FieldErrors(t)["negotiation_id"], "is required")

	res = ts.Do(http.MethodPost, "/api/buyer/orders", buyer.Token,
		orders.BuyerOrderPayload{NegotiationID: 999}).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "negotiation not found")

	// Thread 1 is still negotiating.
	res = ts.Do(http.MethodPost, "/api/buyer/orders", buyer.Token,
		orders.BuyerOrderPayload{NegotiationID: 1}).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only an agreed negotiation can be ordered")

	// The agreed thread 2 belongs to the seeded buyer, not to a fresh one.
	other := ts.FreshBuyer()
	res = ts.Do(http.MethodPost, "/api/buyer/orders", other.Token,
		orders.BuyerOrderPayload{NegotiationID: 2}).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the negotiation belongs to another account")

	// The buyer area is closed for sellers and for requests without a token.
	seller := ts.SeedSellerSession()
	res = ts.Do(http.MethodPost, "/api/buyer/orders", seller.Token,
		orders.BuyerOrderPayload{NegotiationID: 2}).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only buyer accounts can use the buyer area")

	res = ts.Do(http.MethodPost, "/api/buyer/orders", "", orders.BuyerOrderPayload{NegotiationID: 2}).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")
}

// TestSellerOrderTransitions covers the forward-only delivery stages.
func TestSellerOrderTransitions(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	// Order 1 is the seeded row of this supplier and starts at producing.
	envelope := testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, "/api/seller/orders", seller.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 1)
	testutil.RequireEqual(t, "order number", envelope.Items[0].OrderNumber, "1405-0842")
	testutil.RequireEqual(t, "status", envelope.Items[0].Status, db.OrderProducing)

	patch := func(status string, id int64, token string) testutil.HTTPResponse {
		t.Helper()

		return ts.Do(http.MethodPatch, fmt.Sprintf("/api/seller/orders/%d", id), token,
			map[string]string{"status": status})
	}

	// A skipped stage and an unknown stage are both refused.
	res := patch(db.OrderTransit, 1, seller.Token).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "an order can only move to the next stage (loaded)")

	res = patch("bogus", 1, seller.Token).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "an order can only move to the next stage (loaded)")

	// The next stage moves the row, the current and the previous one do not.
	var order db.Order
	patch(db.OrderLoaded, 1, seller.Token).RequireStatus(t, http.StatusOK).Decode(t, &order)
	testutil.RequireEqual(t, "status", order.Status, db.OrderLoaded)

	res = patch(db.OrderProducing, 1, seller.Token).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "an order can only move to the next stage (transit)")

	res = patch(db.OrderLoaded, 1, seller.Token).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "an order can only move to the next stage (transit)")

	patch(db.OrderTransit, 1, seller.Token).RequireStatus(t, http.StatusOK).Decode(t, &order)
	testutil.RequireEqual(t, "status", order.Status, db.OrderTransit)

	patch(db.OrderDelivered, 1, seller.Token).RequireStatus(t, http.StatusOK).Decode(t, &order)
	testutil.RequireEqual(t, "status", order.Status, db.OrderDelivered)

	// Delivered is the end of the flow.
	res = patch(db.OrderDelivered, 1, seller.Token).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the order is already delivered")

	res = patch(db.OrderTransit, 1, seller.Token).RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the order is already delivered")

	// The filter follows the moved row.
	envelope = testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, "/api/seller/orders?status=delivered", seller.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "delivered total", envelope.Total, 1)

	// Unknown ids miss, the orders of another supplier are refused, and a
	// seller without a dossier owns nothing.
	res = patch(db.OrderLoaded, 999, seller.Token).RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "order not found")

	res = patch(db.OrderLoaded, 2, seller.Token).RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the order belongs to another supplier")

	dossierless := ts.FreshSeller()
	res = patch(db.OrderLoaded, 1, dossierless.Token).RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the order belongs to another supplier")

	// The seller area is closed for buyers and for requests without a token.
	buyer := ts.SeedBuyerSession()
	res = patch(db.OrderLoaded, 1, buyer.Token).RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts can use the seller area")

	res = patch(db.OrderLoaded, 1, "").RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	// An unknown stage filter is a 400, not an empty page.
	res = ts.Do(http.MethodGet, "/api/seller/orders?status=bogus", seller.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t),
		"status must be one of producing, loaded, transit, delivered")
}

// TestBuyerOrderFiltersAndPaging covers the buyer dashboard table.
func TestBuyerOrderFiltersAndPaging(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()

	envelope := testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, "/api/buyer/orders", buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 5)
	testutil.RequireEqual(t, "newest order number", envelope.Items[0].OrderNumber, "1405-0842")

	envelope = testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, "/api/buyer/orders?status=delivered", buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "delivered total", envelope.Total, 2)
	for _, order := range envelope.Items {
		testutil.RequireEqual(t, "status", order.Status, db.OrderDelivered)
	}

	res := ts.Do(http.MethodGet, "/api/buyer/orders?status=bogus", buyer.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t),
		"status must be one of producing, loaded, transit, delivered")

	path := testutil.QueryPath("/api/buyer/orders", url.Values{"per_page": {"2"}, "page": {"3"}})
	envelope = testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, path, buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 5)
	testutil.RequireEqual(t, "total_pages", envelope.TotalPages, 3)
	testutil.RequireEqual(t, "items", len(envelope.Items), 1)
	testutil.RequireEqual(t, "last order number", envelope.Items[0].OrderNumber, "1405-0815")

	// A placed order joins the table as the newest producing row.
	ts.Do(http.MethodPost, "/api/buyer/orders", buyer.Token, orders.BuyerOrderPayload{NegotiationID: 2}).
		RequireStatus(t, http.StatusCreated)

	envelope = testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, "/api/buyer/orders?status=producing", buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "producing total", envelope.Total, 2)
	testutil.RequireEqual(t, "newest order number", envelope.Items[0].OrderNumber, "1405-0843")

	// The detail route is owner-only.
	var order db.Order
	ts.Do(http.MethodGet, "/api/buyer/orders/1", buyer.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &order)
	testutil.RequireEqual(t, "order number", order.OrderNumber, "1405-0842")

	other := ts.FreshBuyer()
	res = ts.Do(http.MethodGet, "/api/buyer/orders/1", other.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the order belongs to another account")

	res = ts.Do(http.MethodGet, "/api/buyer/orders/999", buyer.Token, nil).RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "order not found")

	res = ts.Do(http.MethodGet, "/api/buyer/orders", "", nil).RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")
}

// TestOrderDateRange covers the from/to bounds of both order lists. The bounds
// are unix seconds — the shape created_at is returned in — and closed, so an
// order created exactly on a bound stays in the list.
func TestOrderDateRange(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()
	seller := ts.SeedSellerSession()

	all := testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, "/api/buyer/orders", buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "seeded total", all.Total, 5)

	// The seeded rows are dated seedEpoch, -1, -2, -4 and -6 days.
	newest := all.Items[0].CreatedAt
	testutil.RequireEqual(t, "newest is the first row", all.Items[0].ID, int64(1))
	const day = 24 * 60 * 60

	cases := []struct {
		name   string
		values url.Values
		total  int
		ids    []int64
	}{
		{"from three days ago", url.Values{"from": {fmt.Sprint(newest - 3*day)}}, 3, []int64{1, 2, 3}},
		{"to three days ago", url.Values{"to": {fmt.Sprint(newest - 3*day)}}, 2, []int64{4, 5}},
		{"from today", url.Values{"from": {fmt.Sprint(newest)}}, 1, []int64{1}},
		{"closed window", url.Values{
			"from": {fmt.Sprint(newest - 2*day)}, "to": {fmt.Sprint(newest - day)},
		}, 2, []int64{2, 3}},
		{"beyond every row", url.Values{"from": {fmt.Sprint(newest + day)}}, 0, nil},
	}

	for _, testCase := range cases {
		envelope := testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet,
			testutil.QueryPath("/api/buyer/orders", testCase.values), buyer.Token, nil).
			RequireStatus(t, http.StatusOK))

		testutil.RequireEqual(t, testCase.name+" total", envelope.Total, testCase.total)
		if testCase.ids != nil && !slices.Equal(orderIDs(envelope.Items), testCase.ids) {
			t.Errorf("%s ids = %v, want %v", testCase.name, orderIDs(envelope.Items), testCase.ids)
		}
	}

	// The same bounds narrow the seller list to the rows of its legal entity.
	path := testutil.QueryPath("/api/seller/orders", url.Values{"from": {fmt.Sprint(newest - day)}})
	envelope := testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, path, seller.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "seller window total", envelope.Total, 1)
	testutil.RequireEqual(t, "seller window row", envelope.Items[0].OrderNumber, "1405-0842")

	path = testutil.QueryPath("/api/seller/orders", url.Values{"from": {fmt.Sprint(newest + day)}})
	testutil.RequireEqual(t, "seller beyond every row",
		testutil.DecodeList[db.Order](t, ts.Do(http.MethodGet, path, seller.Token, nil).
			RequireStatus(t, http.StatusOK)).Total, 0)

	// A malformed bound is a 400 on both lists, not an empty page.
	for _, list := range []struct {
		path  string
		token string
	}{
		{"/api/buyer/orders", buyer.Token},
		{"/api/seller/orders", seller.Token},
	} {
		res := ts.Do(http.MethodGet, list.path+"?from=yesterday", list.token, nil).
			RequireStatus(t, http.StatusBadRequest)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), "from must be unix seconds")

		res = ts.Do(http.MethodGet, list.path+"?to=-5", list.token, nil).
			RequireStatus(t, http.StatusBadRequest)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), "to must be unix seconds")
	}
}

// orderIDs projects the ids of an order page in the order the API returned.
func orderIDs(orders []db.Order) []int64 {
	ids := make([]int64, 0, len(orders))

	for _, order := range orders {
		ids = append(ids, order.ID)
	}

	return ids
}

func negotiationDetail(t *testing.T, ts *testutil.TestServer, token, area string, id int64) db.NegotiationDetail {
	t.Helper()
	var detail db.NegotiationDetail
	ts.Do(http.MethodGet, fmt.Sprintf("/api/%s/negotiations/%d", area, id), token, nil).RequireStatus(t, http.StatusOK).Decode(t, &detail)
	return detail
}
