package main

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"omderah-backend/internal/db"
)

// TestCreateOrderFromAgreedNegotiation covers placing the order of the seeded
// agreed thread: the server copies every money field of the deal and continues
// the order number sequence.
func TestCreateOrderFromAgreedNegotiation(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()

	res := ts.do(http.MethodPost, "/api/buyer/orders", buyer.token,
		buyerOrderPayload{NegotiationID: 2}).
		requireStatus(t, http.StatusCreated)

	var order db.Order
	res.decode(t, &order)

	requireEqual(t, "order number", order.OrderNumber, "1405-0843")
	requireEqual(t, "buyer", order.BuyerID, buyer.user.ID)
	requireEqual(t, "status", order.Status, db.OrderProducing)
	requireEqual(t, "product title", order.ProductTitle, "پسته اکبری صادراتی")
	requireEqual(t, "unit price", order.UnitPrice, int64(820000))
	requireEqual(t, "total price", order.TotalPrice, int64(84000000))
	requireEqual(t, "quantity", order.QuantityLabel, "۱۰۰ کیلوگرم")
	requireEqual(t, "supplier", order.SupplierName, "خشکبار سبز کرمان")
	requireEqual(t, "supplier location", order.SupplierLocation, "کرمان")

	if order.NegotiationID == nil || *order.NegotiationID != 2 {
		t.Fatalf("negotiation_id = %v, want 2", order.NegotiationID)
	}
	if order.ProductID == nil || *order.ProductID != 7 {
		t.Fatalf("product_id = %v, want 7", order.ProductID)
	}

	// The thread now points back at its order, which is what the chat page
	// reads to print the order number and stage.
	detail := negotiationDetail(t, ts, buyer.token, "buyer", 2)
	if detail.Order == nil {
		t.Fatal("negotiation detail carries no order")
	}
	requireEqual(t, "order number of the thread", detail.Order.OrderNumber, "1405-0843")

	// A thread owns at most one order.
	res = ts.do(http.MethodPost, "/api/buyer/orders", buyer.token,
		buyerOrderPayload{NegotiationID: 2}).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "an order already exists for this negotiation")
}

// TestCreateOrderRejections covers the checks in front of the insert.
func TestCreateOrderRejections(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()

	res := ts.do(http.MethodPost, "/api/buyer/orders", buyer.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "negotiation_id", res.fieldErrors(t)["negotiation_id"], "is required")

	res = ts.do(http.MethodPost, "/api/buyer/orders", buyer.token,
		buyerOrderPayload{NegotiationID: 999}).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "negotiation not found")

	// Thread 1 is still negotiating.
	res = ts.do(http.MethodPost, "/api/buyer/orders", buyer.token,
		buyerOrderPayload{NegotiationID: 1}).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "only an agreed negotiation can be ordered")

	// The agreed thread 2 belongs to the seeded buyer, not to a fresh one.
	other := ts.freshBuyer()
	res = ts.do(http.MethodPost, "/api/buyer/orders", other.token,
		buyerOrderPayload{NegotiationID: 2}).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the negotiation belongs to another account")

	// The buyer area is closed for sellers and for requests without a token.
	seller := ts.seedSellerSession()
	res = ts.do(http.MethodPost, "/api/buyer/orders", seller.token,
		buyerOrderPayload{NegotiationID: 2}).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only buyer accounts can use the buyer area")

	res = ts.do(http.MethodPost, "/api/buyer/orders", "", buyerOrderPayload{NegotiationID: 2}).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")
}

// TestSellerOrderTransitions covers the forward-only delivery stages.
func TestSellerOrderTransitions(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	// Order 1 is the seeded row of this supplier and starts at producing.
	envelope := decodeList[db.Order](t, ts.do(http.MethodGet, "/api/seller/orders", seller.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 1)
	requireEqual(t, "order number", envelope.Items[0].OrderNumber, "1405-0842")
	requireEqual(t, "status", envelope.Items[0].Status, db.OrderProducing)

	patch := func(status string, id int64, token string) httpResponse {
		t.Helper()

		return ts.do(http.MethodPatch, fmt.Sprintf("/api/seller/orders/%d", id), token,
			sellerOrderPayload{Status: status})
	}

	// A skipped stage and an unknown stage are both refused.
	res := patch(db.OrderTransit, 1, seller.token).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "an order can only move to the next stage (loaded)")

	res = patch("bogus", 1, seller.token).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "an order can only move to the next stage (loaded)")

	// The next stage moves the row, the current and the previous one do not.
	var order db.Order
	patch(db.OrderLoaded, 1, seller.token).requireStatus(t, http.StatusOK).decode(t, &order)
	requireEqual(t, "status", order.Status, db.OrderLoaded)

	res = patch(db.OrderProducing, 1, seller.token).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "an order can only move to the next stage (transit)")

	res = patch(db.OrderLoaded, 1, seller.token).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "an order can only move to the next stage (transit)")

	patch(db.OrderTransit, 1, seller.token).requireStatus(t, http.StatusOK).decode(t, &order)
	requireEqual(t, "status", order.Status, db.OrderTransit)

	patch(db.OrderDelivered, 1, seller.token).requireStatus(t, http.StatusOK).decode(t, &order)
	requireEqual(t, "status", order.Status, db.OrderDelivered)

	// Delivered is the end of the flow.
	res = patch(db.OrderDelivered, 1, seller.token).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "the order is already delivered")

	res = patch(db.OrderTransit, 1, seller.token).requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "the order is already delivered")

	// The filter follows the moved row.
	envelope = decodeList[db.Order](t, ts.do(http.MethodGet, "/api/seller/orders?status=delivered", seller.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "delivered total", envelope.Total, 1)

	// Unknown ids miss, the orders of another supplier are refused, and a
	// seller without a dossier owns nothing.
	res = patch(db.OrderLoaded, 999, seller.token).requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "order not found")

	res = patch(db.OrderLoaded, 2, seller.token).requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the order belongs to another supplier")

	dossierless := ts.freshSeller()
	res = patch(db.OrderLoaded, 1, dossierless.token).requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the order belongs to another supplier")

	// The seller area is closed for buyers and for requests without a token.
	buyer := ts.seedBuyerSession()
	res = patch(db.OrderLoaded, 1, buyer.token).requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only seller accounts can use the seller area")

	res = patch(db.OrderLoaded, 1, "").requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	// An unknown stage filter is a 400, not an empty page.
	res = ts.do(http.MethodGet, "/api/seller/orders?status=bogus", seller.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t),
		"status must be one of producing, loaded, transit, delivered")
}

// TestBuyerOrderFiltersAndPaging covers the buyer dashboard table.
func TestBuyerOrderFiltersAndPaging(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()

	envelope := decodeList[db.Order](t, ts.do(http.MethodGet, "/api/buyer/orders", buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 5)
	requireEqual(t, "newest order number", envelope.Items[0].OrderNumber, "1405-0842")

	envelope = decodeList[db.Order](t, ts.do(http.MethodGet, "/api/buyer/orders?status=delivered", buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "delivered total", envelope.Total, 2)
	for _, order := range envelope.Items {
		requireEqual(t, "status", order.Status, db.OrderDelivered)
	}

	res := ts.do(http.MethodGet, "/api/buyer/orders?status=bogus", buyer.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t),
		"status must be one of producing, loaded, transit, delivered")

	path := queryPath("/api/buyer/orders", url.Values{"per_page": {"2"}, "page": {"3"}})
	envelope = decodeList[db.Order](t, ts.do(http.MethodGet, path, buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 5)
	requireEqual(t, "total_pages", envelope.TotalPages, 3)
	requireEqual(t, "items", len(envelope.Items), 1)
	requireEqual(t, "last order number", envelope.Items[0].OrderNumber, "1405-0815")

	// A placed order joins the table as the newest producing row.
	ts.do(http.MethodPost, "/api/buyer/orders", buyer.token, buyerOrderPayload{NegotiationID: 2}).
		requireStatus(t, http.StatusCreated)

	envelope = decodeList[db.Order](t, ts.do(http.MethodGet, "/api/buyer/orders?status=producing", buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "producing total", envelope.Total, 2)
	requireEqual(t, "newest order number", envelope.Items[0].OrderNumber, "1405-0843")

	// The detail route is owner-only.
	var order db.Order
	ts.do(http.MethodGet, "/api/buyer/orders/1", buyer.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &order)
	requireEqual(t, "order number", order.OrderNumber, "1405-0842")

	other := ts.freshBuyer()
	res = ts.do(http.MethodGet, "/api/buyer/orders/1", other.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the order belongs to another account")

	res = ts.do(http.MethodGet, "/api/buyer/orders/999", buyer.token, nil).requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "order not found")

	res = ts.do(http.MethodGet, "/api/buyer/orders", "", nil).requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")
}

// TestOrderDateRange covers the from/to bounds of both order lists. The bounds
// are unix seconds — the shape created_at is returned in — and closed, so an
// order created exactly on a bound stays in the list.
func TestOrderDateRange(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()
	seller := ts.seedSellerSession()

	all := decodeList[db.Order](t, ts.do(http.MethodGet, "/api/buyer/orders", buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "seeded total", all.Total, 5)

	// The seeded rows are dated seedEpoch, -1, -2, -4 and -6 days.
	newest := all.Items[0].CreatedAt
	requireEqual(t, "newest is the first row", all.Items[0].ID, int64(1))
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
		envelope := decodeList[db.Order](t, ts.do(http.MethodGet,
			queryPath("/api/buyer/orders", testCase.values), buyer.token, nil).
			requireStatus(t, http.StatusOK))

		requireEqual(t, testCase.name+" total", envelope.Total, testCase.total)
		if testCase.ids != nil && !slices.Equal(orderIDs(envelope.Items), testCase.ids) {
			t.Errorf("%s ids = %v, want %v", testCase.name, orderIDs(envelope.Items), testCase.ids)
		}
	}

	// The same bounds narrow the seller list to the rows of its legal entity.
	path := queryPath("/api/seller/orders", url.Values{"from": {fmt.Sprint(newest - day)}})
	envelope := decodeList[db.Order](t, ts.do(http.MethodGet, path, seller.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "seller window total", envelope.Total, 1)
	requireEqual(t, "seller window row", envelope.Items[0].OrderNumber, "1405-0842")

	path = queryPath("/api/seller/orders", url.Values{"from": {fmt.Sprint(newest + day)}})
	requireEqual(t, "seller beyond every row",
		decodeList[db.Order](t, ts.do(http.MethodGet, path, seller.token, nil).
			requireStatus(t, http.StatusOK)).Total, 0)

	// A malformed bound is a 400 on both lists, not an empty page.
	for _, list := range []struct {
		path  string
		token string
	}{
		{"/api/buyer/orders", buyer.token},
		{"/api/seller/orders", seller.token},
	} {
		res := ts.do(http.MethodGet, list.path+"?from=yesterday", list.token, nil).
			requireStatus(t, http.StatusBadRequest)
		requireEqual(t, "error", res.errorMessage(t), "from must be unix seconds")

		res = ts.do(http.MethodGet, list.path+"?to=-5", list.token, nil).
			requireStatus(t, http.StatusBadRequest)
		requireEqual(t, "error", res.errorMessage(t), "to must be unix seconds")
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
