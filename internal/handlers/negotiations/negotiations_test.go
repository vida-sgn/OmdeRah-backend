package negotiations_test

import (
	"fmt"
	"net/http"
	"omderah-backend/internal/handlers/negotiations"
	"omderah-backend/internal/handlers/testutil"
	"testing"

	"omderah-backend/internal/db"
)

// negotiations.NegotiationDetail reads one thread through the buyer or the seller route, so a
// test can assert that both sides answer the same object.
func negotiationDetailHelper(t *testing.T, ts *testutil.TestServer, token, area string, id int64) db.NegotiationDetail {
	t.Helper()

	var detail db.NegotiationDetail
	ts.Do(http.MethodGet, fmt.Sprintf("/api/%s/negotiations/%d", area, id), token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &detail)

	return detail
}

// createNegotiation opens one thread from a catalogue product.
func createNegotiation(t *testing.T, ts *testutil.TestServer, token string, productID int64) db.Negotiation {
	t.Helper()

	var negotiation db.Negotiation
	ts.Do(http.MethodPost, "/api/buyer/negotiations", token,
		negotiations.BuyerNegotiationPayload{ProductID: productID}).
		RequireStatus(t, http.StatusCreated).
		Decode(t, &negotiation)

	return negotiation
}

// TestCreateNegotiationFromProduct covers the thread a buyer opens from a
// catalogue product: the codes continue the seed sequences, the supplier fields
// and the base price come from the product, and the seller side is the account
// behind the supplier's legal name.
func TestCreateNegotiationFromProduct(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()
	seller := ts.SeedSellerSession()

	negotiation := createNegotiation(t, ts, buyer.Token, 1)

	testutil.RequireEqual(t, "code", negotiation.Code, "NEGO-1405-04")
	testutil.RequireEqual(t, "invoice code", negotiation.InvoiceCode, "INV-1405-8822")
	testutil.RequireEqual(t, "buyer", negotiation.BuyerID, buyer.User.ID)
	testutil.RequireEqual(t, "product title", negotiation.ProductTitle, "برنج طارم هاشمی درجه یک")
	testutil.RequireEqual(t, "supplier", negotiation.SupplierName, "شالیکوبی خوشه طلایی")
	testutil.RequireEqual(t, "location", negotiation.Location, "مازندران · بابل")
	testutil.RequireEqual(t, "base price", negotiation.BasePrice, int64(128000))
	testutil.RequireEqual(t, "last offer", negotiation.LastOfferPrice, int64(128000))
	testutil.RequireEqual(t, "unit weight", negotiation.UnitWeightLabel, "۵۰۰ کیلوگرم")
	testutil.RequireEqual(t, "status", negotiation.Status, db.NegotiationNegotiating)
	testutil.RequireEqual(t, "status label", negotiation.StatusLabel, db.NegotiationLabelNegotiating)
	testutil.RequireEqual(t, "tab", negotiation.CategoryGroup, db.CategoryGroupActive)

	// A product only stores the supplier's name; the handler resolves it through
	// the legal name of the seller dossiers, so the thread belongs to that
	// seller from its first message.
	if negotiation.SellerID == nil {
		t.Fatal("seller_id is empty")
	}
	testutil.RequireEqual(t, "seller", *negotiation.SellerID, seller.User.ID)
	if negotiation.ProductID == nil {
		t.Fatal("product_id is empty")
	}
	testutil.RequireEqual(t, "product", *negotiation.ProductID, int64(1))

	// A catalogue product knows neither the representative nor the bagging, so
	// the API leaves both empty instead of inventing one.
	testutil.RequireEqual(t, "rep name", negotiation.RepName, "")
	testutil.RequireEqual(t, "bags", negotiation.BagsText, "")

	// The seller side reads the very same thread.
	detail := negotiationDetailHelper(t, ts, seller.Token, "seller", negotiation.ID)
	testutil.RequireEqual(t, "seller side code", detail.Code, "NEGO-1405-04")
	testutil.RequireEqual(t, "seller side buyer", detail.BuyerID, buyer.User.ID)

	// It is the only thread of that buyer.
	envelope := testutil.DecodeList[db.Negotiation](t, ts.Do(http.MethodGet, "/api/buyer/negotiations", buyer.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 1)
	testutil.RequireEqual(t, "newest id", envelope.Items[0].ID, negotiation.ID)
}

// TestCreateNegotiationRejections covers the checks in front of the insert.
func TestCreateNegotiationRejections(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	res := ts.Do(http.MethodPost, "/api/buyer/negotiations", buyer.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "product_id", res.FieldErrors(t)["product_id"], "is required")

	res = ts.Do(http.MethodPost, "/api/buyer/negotiations", buyer.Token,
		negotiations.BuyerNegotiationPayload{ProductID: 999}).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "product not found")

	// "بازرگانی برنج شمال" has no seller dossier, so a thread would have no one
	// to read it.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations", buyer.Token,
		negotiations.BuyerNegotiationPayload{ProductID: 2}).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "this supplier has no seller account yet")

	// The buyer area is closed for sellers and for requests without a token.
	seller := ts.FreshSeller()
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations", seller.Token,
		negotiations.BuyerNegotiationPayload{ProductID: 1}).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only buyer accounts can use the buyer area")

	res = ts.Do(http.MethodPost, "/api/buyer/negotiations", "", negotiations.BuyerNegotiationPayload{ProductID: 1}).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")
}

// TestNegotiationMessages covers the chat of both parties: the body is trimmed
// and the author line is built server-side.
func TestNegotiationMessages(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()
	seller := ts.SeedSellerSession()

	res := ts.Do(http.MethodPost, "/api/buyer/negotiations/1/messages", buyer.Token,
		negotiations.NegotiationMessagePayload{Body: "  امکان ارسال فوری هست؟  "}).
		RequireStatus(t, http.StatusCreated)

	var message db.NegotiationMessage
	res.Decode(t, &message)

	testutil.RequireEqual(t, "negotiation", message.NegotiationID, int64(1))
	testutil.RequireEqual(t, "role", message.SenderRole, db.NegotiationPartyBuyer)
	testutil.RequireEqual(t, "author", message.SenderName, "خریدار")
	testutil.RequireEqual(t, "body", message.Body, "امکان ارسال فوری هست؟")

	// An empty bubble is a validation error, not an empty message.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/messages", buyer.Token,
		negotiations.NegotiationMessagePayload{Body: "   "}).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "body", res.FieldErrors(t)["body"], "is required")

	// The seller reply carries the "rep · supplier" author line.
	res = ts.Do(http.MethodPost, "/api/seller/negotiations/1/messages", seller.Token,
		negotiations.NegotiationMessagePayload{Body: "بله، فردا ارسال می‌کنیم."}).
		RequireStatus(t, http.StatusCreated)
	res.Decode(t, &message)

	testutil.RequireEqual(t, "role", message.SenderRole, db.NegotiationPartySeller)
	testutil.RequireEqual(t, "author", message.SenderName, "حسین رضایی · شالیکوبی خوشه طلایی")

	// The chat keeps its order: two seed bubbles, then the two new ones.
	detail := negotiationDetailHelper(t, ts, buyer.Token, "buyer", 1)
	testutil.RequireEqual(t, "messages", len(detail.Messages), 4)
	testutil.RequireEqual(t, "last author", detail.Messages[3].SenderRole, db.NegotiationPartySeller)
	testutil.RequireEqual(t, "last body", detail.Messages[3].Body, "بله، فردا ارسال می‌کنیم.")

	// A thread of another buyer stays closed.
	other := ts.FreshBuyer()
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/messages", other.Token,
		negotiations.NegotiationMessagePayload{Body: "سلام"}).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the negotiation belongs to another account")

	// A thread of another seller stays closed as well.
	foreignSeller := ts.FreshSeller()
	res = ts.Do(http.MethodPost, "/api/seller/negotiations/1/messages", foreignSeller.Token,
		negotiations.NegotiationMessagePayload{Body: "سلام"}).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the negotiation belongs to another account")
}

// TestNegotiationProposals covers sending an offer and accepting one: only a
// pending seller proposal can be accepted, every other pending offer of the
// thread is rejected, and the thread moves to agreed.
func TestNegotiationProposals(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()

	// The buyer's counter offer becomes the last offer of the thread.
	res := ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals", buyer.Token,
		negotiations.NegotiationProposalPayload{Price: 124000, QuantityLabel: "۵,۰۰۰ کیلوگرم"}).
		RequireStatus(t, http.StatusCreated)

	var proposal db.NegotiationProposal
	res.Decode(t, &proposal)

	testutil.RequireEqual(t, "offered by", proposal.OfferedBy, db.NegotiationPartyBuyer)
	testutil.RequireEqual(t, "price", proposal.Price, int64(124000))
	testutil.RequireEqual(t, "status", proposal.Status, db.ProposalPending)

	detail := negotiationDetailHelper(t, ts, buyer.Token, "buyer", 1)
	testutil.RequireEqual(t, "last offer", detail.LastOfferPrice, int64(124000))

	// An empty offer is a validation error.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals", buyer.Token,
		negotiations.NegotiationProposalPayload{Price: 0, QuantityLabel: "  "}).
		RequireStatus(t, http.StatusBadRequest)
	fields := res.FieldErrors(t)
	testutil.RequireEqual(t, "price", fields["price"], "must be a positive amount")
	testutil.RequireEqual(t, "quantity_label", fields["quantity_label"], "is required")

	// Accepting the pending seller proposal 1 agrees the thread and rejects the
	// buyer counter offer.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals/1/accept", buyer.Token, nil).
		RequireStatus(t, http.StatusOK)

	var accepted db.NegotiationDetail
	res.Decode(t, &accepted)

	testutil.RequireEqual(t, "status", accepted.Status, db.NegotiationAgreed)
	testutil.RequireEqual(t, "status label", accepted.StatusLabel, db.NegotiationLabelAgreed)
	testutil.RequireEqual(t, "proposals", len(accepted.Proposals), 2)
	testutil.RequireEqual(t, "accepted proposal", accepted.Proposals[0].Status, db.ProposalAccepted)
	testutil.RequireEqual(t, "counter offer", accepted.Proposals[1].Status, db.ProposalRejected)

	// The stored money fields are not repriced by the accept.
	testutil.RequireEqual(t, "base price", accepted.BasePrice, int64(130000))
	testutil.RequireEqual(t, "goods total", accepted.GoodsTotal, int64(630000000))
	testutil.RequireEqual(t, "final amount", accepted.FinalAmount, int64(633000000))

	// An accepted proposal cannot be accepted twice.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals/1/accept", buyer.Token, nil).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only a pending proposal can be accepted")

	// Proposal 3 of thread 3 is a pending buyer offer: only sellers propose what
	// a buyer may accept.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/3/proposals/3/accept", buyer.Token, nil).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only a seller proposal can be accepted")

	// Unknown, malformed and foreign proposals.
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals/999/accept", buyer.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "proposal not found")

	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals/abc/accept", buyer.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid proposal id")

	other := ts.FreshBuyer()
	res = ts.Do(http.MethodPost, "/api/buyer/negotiations/1/proposals/1/accept", other.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the negotiation belongs to another account")
}

// TestNegotiationInvoice covers the invoice preview: every amount is the stored
// one, and goods plus shipping is the final amount.
func TestNegotiationInvoice(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()

	var invoice db.NegotiationInvoice
	ts.Do(http.MethodGet, "/api/buyer/negotiations/2/invoice", buyer.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &invoice)

	testutil.RequireEqual(t, "negotiation", invoice.NegotiationID, int64(2))
	testutil.RequireEqual(t, "invoice code", invoice.InvoiceCode, "INV-1405-8815")
	testutil.RequireEqual(t, "base price", invoice.BasePrice, int64(840000))
	testutil.RequireEqual(t, "last offer", invoice.LastOffer, int64(820000))
	testutil.RequireEqual(t, "goods total", invoice.GoodsTotal, int64(82000000))
	testutil.RequireEqual(t, "shipping", invoice.ShippingCost, int64(2000000))
	testutil.RequireEqual(t, "final amount", invoice.FinalAmount, int64(84000000))
	testutil.RequireEqual(t, "goods plus shipping", invoice.GoodsTotal+invoice.ShippingCost, invoice.FinalAmount)
	testutil.RequireEqual(t, "status", invoice.Status, db.NegotiationAgreed)

	// The detail embeds the very same projection.
	detail := negotiationDetailHelper(t, ts, buyer.Token, "buyer", 2)
	testutil.RequireEqual(t, "detail invoice code", detail.Invoice.InvoiceCode, invoice.InvoiceCode)
	testutil.RequireEqual(t, "detail final amount", detail.Invoice.FinalAmount, invoice.FinalAmount)

	// A fresh thread agreed nothing yet, so every total stays zero.
	created := createNegotiation(t, ts, buyer.Token, 1)
	fresh := negotiationDetailHelper(t, ts, buyer.Token, "buyer", created.ID)
	testutil.RequireEqual(t, "goods total", fresh.Invoice.GoodsTotal, int64(0))
	testutil.RequireEqual(t, "shipping", fresh.Invoice.ShippingCost, int64(0))
	testutil.RequireEqual(t, "final amount", fresh.Invoice.FinalAmount, int64(0))

	// The invoice of another buyer's thread stays closed.
	other := ts.FreshBuyer()
	res := ts.Do(http.MethodGet, "/api/buyer/negotiations/2/invoice", other.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the negotiation belongs to another account")

	res = ts.Do(http.MethodGet, "/api/buyer/negotiations/999/invoice", buyer.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "negotiation not found")
}

// TestSellerNegotiationDetail covers the seller side of the chat: its list, its
// detail route and the ownership checks of the seller area.
func TestSellerNegotiationDetail(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.SeedBuyerSession()
	seller := ts.SeedSellerSession()

	// Both sides read the same object.
	buyerDetail := negotiationDetailHelper(t, ts, buyer.Token, "buyer", 1)
	sellerDetail := negotiationDetailHelper(t, ts, seller.Token, "seller", 1)

	testutil.RequireEqual(t, "code", sellerDetail.Code, buyerDetail.Code)
	testutil.RequireEqual(t, "status", sellerDetail.Status, buyerDetail.Status)
	testutil.RequireEqual(t, "last offer", sellerDetail.LastOfferPrice, buyerDetail.LastOfferPrice)
	testutil.RequireEqual(t, "messages", len(sellerDetail.Messages), len(buyerDetail.Messages))
	testutil.RequireEqual(t, "proposals", len(sellerDetail.Proposals), len(buyerDetail.Proposals))

	// The seeded threads are all of this seller.
	envelope := testutil.DecodeList[db.Negotiation](t, ts.Do(http.MethodGet, "/api/seller/negotiations", seller.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "total", envelope.Total, 3)

	// The archived tab is empty until a thread is filed away.
	envelope = testutil.DecodeList[db.Negotiation](t, ts.Do(http.MethodGet, "/api/seller/negotiations?tab=archived", seller.Token, nil).
		RequireStatus(t, http.StatusOK))
	testutil.RequireEqual(t, "archived total", envelope.Total, 0)

	res := ts.Do(http.MethodGet, "/api/seller/negotiations?tab=bogus", seller.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "tab must be active or archived")

	// A thread of another seller is refused.
	otherSeller := ts.FreshSeller()
	res = ts.Do(http.MethodGet, "/api/seller/negotiations/1", otherSeller.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the negotiation belongs to another account")

	// An unknown thread is a 404, a malformed id a 400.
	res = ts.Do(http.MethodGet, "/api/seller/negotiations/999", seller.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "negotiation not found")

	res = ts.Do(http.MethodGet, "/api/seller/negotiations/abc", seller.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid negotiation id")

	// The seller area is closed for buyers and for requests without a token.
	res = ts.Do(http.MethodGet, "/api/seller/negotiations/1", buyer.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts can use the seller area")

	res = ts.Do(http.MethodGet, "/api/seller/negotiations/1", "", nil).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	// The buyer route mirrors the protection.
	res = ts.Do(http.MethodGet, "/api/buyer/negotiations/1", otherSeller.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only buyer accounts can use the buyer area")
}
