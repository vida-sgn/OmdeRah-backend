package main

import (
	"fmt"
	"net/http"
	"testing"

	"omderah-backend/internal/db"
)

// negotiationDetail reads one thread through the buyer or the seller route, so a
// test can assert that both sides answer the same object.
func negotiationDetail(t *testing.T, ts *testServer, token, area string, id int64) db.NegotiationDetail {
	t.Helper()

	var detail db.NegotiationDetail
	ts.do(http.MethodGet, fmt.Sprintf("/api/%s/negotiations/%d", area, id), token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &detail)

	return detail
}

// createNegotiation opens one thread from a catalogue product.
func createNegotiation(t *testing.T, ts *testServer, token string, productID int64) db.Negotiation {
	t.Helper()

	var negotiation db.Negotiation
	ts.do(http.MethodPost, "/api/buyer/negotiations", token,
		buyerNegotiationPayload{ProductID: productID}).
		requireStatus(t, http.StatusCreated).
		decode(t, &negotiation)

	return negotiation
}

// TestCreateNegotiationFromProduct covers the thread a buyer opens from a
// catalogue product: the codes continue the seed sequences, the supplier fields
// and the base price come from the product, and the seller side is the account
// behind the supplier's legal name.
func TestCreateNegotiationFromProduct(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()
	seller := ts.seedSellerSession()

	negotiation := createNegotiation(t, ts, buyer.token, 1)

	requireEqual(t, "code", negotiation.Code, "NEGO-1405-04")
	requireEqual(t, "invoice code", negotiation.InvoiceCode, "INV-1405-8822")
	requireEqual(t, "buyer", negotiation.BuyerID, buyer.user.ID)
	requireEqual(t, "product title", negotiation.ProductTitle, "برنج طارم هاشمی درجه یک")
	requireEqual(t, "supplier", negotiation.SupplierName, "شالیکوبی خوشه طلایی")
	requireEqual(t, "location", negotiation.Location, "مازندران · بابل")
	requireEqual(t, "base price", negotiation.BasePrice, int64(128000))
	requireEqual(t, "last offer", negotiation.LastOfferPrice, int64(128000))
	requireEqual(t, "unit weight", negotiation.UnitWeightLabel, "۵۰۰ کیلوگرم")
	requireEqual(t, "status", negotiation.Status, db.NegotiationNegotiating)
	requireEqual(t, "status label", negotiation.StatusLabel, db.NegotiationLabelNegotiating)
	requireEqual(t, "tab", negotiation.CategoryGroup, db.CategoryGroupActive)

	// A product only stores the supplier's name; the handler resolves it through
	// the legal name of the seller dossiers, so the thread belongs to that
	// seller from its first message.
	if negotiation.SellerID == nil {
		t.Fatal("seller_id is empty")
	}
	requireEqual(t, "seller", *negotiation.SellerID, seller.user.ID)
	if negotiation.ProductID == nil {
		t.Fatal("product_id is empty")
	}
	requireEqual(t, "product", *negotiation.ProductID, int64(1))

	// A catalogue product knows neither the representative nor the bagging, so
	// the API leaves both empty instead of inventing one.
	requireEqual(t, "rep name", negotiation.RepName, "")
	requireEqual(t, "bags", negotiation.BagsText, "")

	// The seller side reads the very same thread.
	detail := negotiationDetail(t, ts, seller.token, "seller", negotiation.ID)
	requireEqual(t, "seller side code", detail.Code, "NEGO-1405-04")
	requireEqual(t, "seller side buyer", detail.BuyerID, buyer.user.ID)

	// It is the only thread of that buyer.
	envelope := decodeList[db.Negotiation](t, ts.do(http.MethodGet, "/api/buyer/negotiations", buyer.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 1)
	requireEqual(t, "newest id", envelope.Items[0].ID, negotiation.ID)
}

// TestCreateNegotiationRejections covers the checks in front of the insert.
func TestCreateNegotiationRejections(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

	res := ts.do(http.MethodPost, "/api/buyer/negotiations", buyer.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "product_id", res.fieldErrors(t)["product_id"], "is required")

	res = ts.do(http.MethodPost, "/api/buyer/negotiations", buyer.token,
		buyerNegotiationPayload{ProductID: 999}).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "product not found")

	// "بازرگانی برنج شمال" has no seller dossier, so a thread would have no one
	// to read it.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations", buyer.token,
		buyerNegotiationPayload{ProductID: 2}).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "this supplier has no seller account yet")

	// The buyer area is closed for sellers and for requests without a token.
	seller := ts.freshSeller()
	res = ts.do(http.MethodPost, "/api/buyer/negotiations", seller.token,
		buyerNegotiationPayload{ProductID: 1}).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only buyer accounts can use the buyer area")

	res = ts.do(http.MethodPost, "/api/buyer/negotiations", "", buyerNegotiationPayload{ProductID: 1}).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")
}

// TestNegotiationMessages covers the chat of both parties: the body is trimmed
// and the author line is built server-side.
func TestNegotiationMessages(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()
	seller := ts.seedSellerSession()

	res := ts.do(http.MethodPost, "/api/buyer/negotiations/1/messages", buyer.token,
		negotiationMessagePayload{Body: "  امکان ارسال فوری هست؟  "}).
		requireStatus(t, http.StatusCreated)

	var message db.NegotiationMessage
	res.decode(t, &message)

	requireEqual(t, "negotiation", message.NegotiationID, int64(1))
	requireEqual(t, "role", message.SenderRole, db.NegotiationPartyBuyer)
	requireEqual(t, "author", message.SenderName, "خریدار")
	requireEqual(t, "body", message.Body, "امکان ارسال فوری هست؟")

	// An empty bubble is a validation error, not an empty message.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/messages", buyer.token,
		negotiationMessagePayload{Body: "   "}).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "body", res.fieldErrors(t)["body"], "is required")

	// The seller reply carries the "rep · supplier" author line.
	res = ts.do(http.MethodPost, "/api/seller/negotiations/1/messages", seller.token,
		negotiationMessagePayload{Body: "بله، فردا ارسال می‌کنیم."}).
		requireStatus(t, http.StatusCreated)
	res.decode(t, &message)

	requireEqual(t, "role", message.SenderRole, db.NegotiationPartySeller)
	requireEqual(t, "author", message.SenderName, "حسین رضایی · شالیکوبی خوشه طلایی")

	// The chat keeps its order: two seed bubbles, then the two new ones.
	detail := negotiationDetail(t, ts, buyer.token, "buyer", 1)
	requireEqual(t, "messages", len(detail.Messages), 4)
	requireEqual(t, "last author", detail.Messages[3].SenderRole, db.NegotiationPartySeller)
	requireEqual(t, "last body", detail.Messages[3].Body, "بله، فردا ارسال می‌کنیم.")

	// A thread of another buyer stays closed.
	other := ts.freshBuyer()
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/messages", other.token,
		negotiationMessagePayload{Body: "سلام"}).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the negotiation belongs to another account")

	// A thread of another seller stays closed as well.
	foreignSeller := ts.freshSeller()
	res = ts.do(http.MethodPost, "/api/seller/negotiations/1/messages", foreignSeller.token,
		negotiationMessagePayload{Body: "سلام"}).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the negotiation belongs to another account")
}

// TestNegotiationProposals covers sending an offer and accepting one: only a
// pending seller proposal can be accepted, every other pending offer of the
// thread is rejected, and the thread moves to agreed.
func TestNegotiationProposals(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()

	// The buyer's counter offer becomes the last offer of the thread.
	res := ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals", buyer.token,
		negotiationProposalPayload{Price: 124000, QuantityLabel: "۵,۰۰۰ کیلوگرم"}).
		requireStatus(t, http.StatusCreated)

	var proposal db.NegotiationProposal
	res.decode(t, &proposal)

	requireEqual(t, "offered by", proposal.OfferedBy, db.NegotiationPartyBuyer)
	requireEqual(t, "price", proposal.Price, int64(124000))
	requireEqual(t, "status", proposal.Status, db.ProposalPending)

	detail := negotiationDetail(t, ts, buyer.token, "buyer", 1)
	requireEqual(t, "last offer", detail.LastOfferPrice, int64(124000))

	// An empty offer is a validation error.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals", buyer.token,
		negotiationProposalPayload{Price: 0, QuantityLabel: "  "}).
		requireStatus(t, http.StatusBadRequest)
	fields := res.fieldErrors(t)
	requireEqual(t, "price", fields["price"], "must be a positive amount")
	requireEqual(t, "quantity_label", fields["quantity_label"], "is required")

	// Accepting the pending seller proposal 1 agrees the thread and rejects the
	// buyer counter offer.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals/1/accept", buyer.token, nil).
		requireStatus(t, http.StatusOK)

	var accepted db.NegotiationDetail
	res.decode(t, &accepted)

	requireEqual(t, "status", accepted.Status, db.NegotiationAgreed)
	requireEqual(t, "status label", accepted.StatusLabel, db.NegotiationLabelAgreed)
	requireEqual(t, "proposals", len(accepted.Proposals), 2)
	requireEqual(t, "accepted proposal", accepted.Proposals[0].Status, db.ProposalAccepted)
	requireEqual(t, "counter offer", accepted.Proposals[1].Status, db.ProposalRejected)

	// The stored money fields are not repriced by the accept.
	requireEqual(t, "base price", accepted.BasePrice, int64(130000))
	requireEqual(t, "goods total", accepted.GoodsTotal, int64(630000000))
	requireEqual(t, "final amount", accepted.FinalAmount, int64(633000000))

	// An accepted proposal cannot be accepted twice.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals/1/accept", buyer.token, nil).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "only a pending proposal can be accepted")

	// Proposal 3 of thread 3 is a pending buyer offer: only sellers propose what
	// a buyer may accept.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/3/proposals/3/accept", buyer.token, nil).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "only a seller proposal can be accepted")

	// Unknown, malformed and foreign proposals.
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals/999/accept", buyer.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "proposal not found")

	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals/abc/accept", buyer.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid proposal id")

	other := ts.freshBuyer()
	res = ts.do(http.MethodPost, "/api/buyer/negotiations/1/proposals/1/accept", other.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the negotiation belongs to another account")
}

// TestNegotiationInvoice covers the invoice preview: every amount is the stored
// one, and goods plus shipping is the final amount.
func TestNegotiationInvoice(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()

	var invoice db.NegotiationInvoice
	ts.do(http.MethodGet, "/api/buyer/negotiations/2/invoice", buyer.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &invoice)

	requireEqual(t, "negotiation", invoice.NegotiationID, int64(2))
	requireEqual(t, "invoice code", invoice.InvoiceCode, "INV-1405-8815")
	requireEqual(t, "base price", invoice.BasePrice, int64(840000))
	requireEqual(t, "last offer", invoice.LastOffer, int64(820000))
	requireEqual(t, "goods total", invoice.GoodsTotal, int64(82000000))
	requireEqual(t, "shipping", invoice.ShippingCost, int64(2000000))
	requireEqual(t, "final amount", invoice.FinalAmount, int64(84000000))
	requireEqual(t, "goods plus shipping", invoice.GoodsTotal+invoice.ShippingCost, invoice.FinalAmount)
	requireEqual(t, "status", invoice.Status, db.NegotiationAgreed)

	// The detail embeds the very same projection.
	detail := negotiationDetail(t, ts, buyer.token, "buyer", 2)
	requireEqual(t, "detail invoice code", detail.Invoice.InvoiceCode, invoice.InvoiceCode)
	requireEqual(t, "detail final amount", detail.Invoice.FinalAmount, invoice.FinalAmount)

	// A fresh thread agreed nothing yet, so every total stays zero.
	created := createNegotiation(t, ts, buyer.token, 1)
	fresh := negotiationDetail(t, ts, buyer.token, "buyer", created.ID)
	requireEqual(t, "goods total", fresh.Invoice.GoodsTotal, int64(0))
	requireEqual(t, "shipping", fresh.Invoice.ShippingCost, int64(0))
	requireEqual(t, "final amount", fresh.Invoice.FinalAmount, int64(0))

	// The invoice of another buyer's thread stays closed.
	other := ts.freshBuyer()
	res := ts.do(http.MethodGet, "/api/buyer/negotiations/2/invoice", other.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the negotiation belongs to another account")

	res = ts.do(http.MethodGet, "/api/buyer/negotiations/999/invoice", buyer.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "negotiation not found")
}

// TestSellerNegotiationDetail covers the seller side of the chat: its list, its
// detail route and the ownership checks of the seller area.
func TestSellerNegotiationDetail(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.seedBuyerSession()
	seller := ts.seedSellerSession()

	// Both sides read the same object.
	buyerDetail := negotiationDetail(t, ts, buyer.token, "buyer", 1)
	sellerDetail := negotiationDetail(t, ts, seller.token, "seller", 1)

	requireEqual(t, "code", sellerDetail.Code, buyerDetail.Code)
	requireEqual(t, "status", sellerDetail.Status, buyerDetail.Status)
	requireEqual(t, "last offer", sellerDetail.LastOfferPrice, buyerDetail.LastOfferPrice)
	requireEqual(t, "messages", len(sellerDetail.Messages), len(buyerDetail.Messages))
	requireEqual(t, "proposals", len(sellerDetail.Proposals), len(buyerDetail.Proposals))

	// The seeded threads are all of this seller.
	envelope := decodeList[db.Negotiation](t, ts.do(http.MethodGet, "/api/seller/negotiations", seller.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "total", envelope.Total, 3)

	// The archived tab is empty until a thread is filed away.
	envelope = decodeList[db.Negotiation](t, ts.do(http.MethodGet, "/api/seller/negotiations?tab=archived", seller.token, nil).
		requireStatus(t, http.StatusOK))
	requireEqual(t, "archived total", envelope.Total, 0)

	res := ts.do(http.MethodGet, "/api/seller/negotiations?tab=bogus", seller.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "tab must be active or archived")

	// A thread of another seller is refused.
	otherSeller := ts.freshSeller()
	res = ts.do(http.MethodGet, "/api/seller/negotiations/1", otherSeller.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the negotiation belongs to another account")

	// An unknown thread is a 404, a malformed id a 400.
	res = ts.do(http.MethodGet, "/api/seller/negotiations/999", seller.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "negotiation not found")

	res = ts.do(http.MethodGet, "/api/seller/negotiations/abc", seller.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid negotiation id")

	// The seller area is closed for buyers and for requests without a token.
	res = ts.do(http.MethodGet, "/api/seller/negotiations/1", buyer.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only seller accounts can use the seller area")

	res = ts.do(http.MethodGet, "/api/seller/negotiations/1", "", nil).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	// The buyer route mirrors the protection.
	res = ts.do(http.MethodGet, "/api/buyer/negotiations/1", otherSeller.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only buyer accounts can use the buyer area")
}
