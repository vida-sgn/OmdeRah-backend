package negotiations

import (
	"errors"
	"log"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strconv"
	"strings"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

// Handler serves the negotiations HTTP endpoints.
type Handler struct {
	*common.Server
}

// New constructs a negotiations Handler.
func New(s *common.Server) *Handler {
	return &Handler{Server: s}
}

// buyerSenderName labels a buyer bubble posted through the API. The accounts
// only carry a phone number, so the buyer side is labelled by its role; the
// buyer dashboard already prints its own bubbles' author as "شما".
const buyerSenderName = "خریدار"

// NegotiationMessagePayload is the body of POST …/messages: the chat input of
// the page only sends free text.
type NegotiationMessagePayload struct {
	Body string `json:"body"`
}

// BuyerNegotiationPayload is the body of POST /api/buyer/negotiations: the
// catalogue product the caller wants to negotiate about. Every other field of
// the thread is built from that product on the server.
type BuyerNegotiationPayload struct {
	ProductID int64 `json:"product_id"`
}

// NegotiationProposalPayload is the body of POST …/proposals; the price is
// integer tomans per kilo, like every other amount of the tables.
type NegotiationProposalPayload struct {
	Price         int64  `json:"price"`
	QuantityLabel string `json:"quantity_label"`
}

// handleBuyerNegotiations lists the negotiations of the calling buyer: ?tab=
// keeps one page tab (active or archived) and ?q= matches the product title,
// the supplier name or the code, exactly like the page filter.
func (h *Handler) HandleBuyerNegotiations(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	h.writeNegotiationList(w, r, claims.UserID, 0)
}

// handleCreateBuyerNegotiation opens a thread from one catalogue product for
// the calling buyer: the codes continue the seed sequences, the supplier fields
// and the base price come from the product, and the seller side is the account
// behind the product's supplier name — a product stores the supplier as a name,
// so it is resolved through the legal name of the seller dossiers. A supplier
// without a seller account answers 409 instead of opening a thread no one would
// ever read. A buy request has no supplier to talk to, so there is deliberately
// no sibling route for it.
func (h *Handler) HandleCreateBuyerNegotiation(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	var payload BuyerNegotiationPayload
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	if payload.ProductID <= 0 {
		common.WriteValidation(w, map[string]string{"product_id": "is required"})
		return
	}

	product, err := h.Store.Product(r.Context(), payload.ProductID)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("create negotiation: load product %d: %v", payload.ProductID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the product")
		return
	}

	sellerID, err := h.Store.SellerIDByLegalName(r.Context(), product.SupplierName)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusConflict, "this supplier has no seller account yet")
		return
	}
	if err != nil {
		log.Printf("create negotiation: resolve seller of %q: %v", product.SupplierName, err)
		common.WriteError(w, http.StatusInternalServerError, "could not resolve the supplier")
		return
	}

	negotiation, err := h.Store.CreateNegotiation(r.Context(), db.NewNegotiation{
		BuyerID:         claims.UserID,
		SellerID:        sellerID,
		ProductID:       product.ID,
		ProductTitle:    product.Title,
		SupplierName:    product.SupplierName,
		Location:        product.SupplierLocation,
		BasePrice:       product.PriceFrom,
		UnitWeightLabel: product.MinOrderLabel,
		ImageURL:        product.ImageURL,
		CreatedAt:       time.Now().Unix(),
	})
	if err != nil {
		log.Printf("create negotiation for product %d: %v", product.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not create the negotiation")
		return
	}

	common.WriteJSON(w, http.StatusCreated, negotiation)
}

// handleSellerNegotiations lists the same threads from the seller side; the
// seller dashboard's bot-negotiation rows are read-only summaries of these
// rows, so there is no separate list.
func (h *Handler) HandleSellerNegotiations(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.SellerArea(w, r)
	if !ok {
		return
	}

	h.writeNegotiationList(w, r, 0, claims.UserID)
}

// handleSellerNegotiation returns one thread of the caller with its messages,
// its proposals, the invoice preview and the order: the same detail object the
// buyer route answers, so the seller chat shows the history of the case.
func (h *Handler) HandleSellerNegotiation(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.SellerArea(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForSeller(w, r, claims)
	if !ok {
		return
	}

	h.writeNegotiationDetail(w, r, negotiation.ID)
}

// writeNegotiationList answers one page of the threads matching the query
// string; the caller sets exactly one of buyerID and sellerID.
func (h *Handler) writeNegotiationList(w http.ResponseWriter, r *http.Request, buyerID, sellerID int64) {
	tab := strings.TrimSpace(r.URL.Query().Get("tab"))
	if !db.ValidNegotiationTab(tab) {
		common.WriteError(w, http.StatusBadRequest, "tab must be active or archived")
		return
	}

	page, perPage := common.Pagination(r)

	negotiations, total, err := h.Store.Negotiations(r.Context(), db.NegotiationQuery{
		BuyerID:  buyerID,
		SellerID: sellerID,
		Tab:      tab,
		Search:   strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:    perPage,
		Offset:   (page - 1) * perPage,
	})
	if err != nil {
		log.Printf("list negotiations (buyer %d, seller %d): %v", buyerID, sellerID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load negotiations")
		return
	}

	common.WriteList(w, negotiations, total, page, perPage)
}

// handleBuyerNegotiation returns one thread of the caller with its messages,
// its proposals and the invoice preview.
func (h *Handler) HandleBuyerNegotiation(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForBuyer(w, r, claims)
	if !ok {
		return
	}

	h.writeNegotiationDetail(w, r, negotiation.ID)
}

// handleBuyerNegotiationInvoice answers with the invoice preview object of one
// thread; every amount is the stored one, nothing is recomputed.
func (h *Handler) HandleBuyerNegotiationInvoice(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForBuyer(w, r, claims)
	if !ok {
		return
	}

	common.WriteJSON(w, http.StatusOK, negotiation.Invoice())
}

// handleBuyerNegotiationMessage appends a buyer message to one thread.
func (h *Handler) HandleBuyerNegotiationMessage(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForBuyer(w, r, claims)
	if !ok {
		return
	}

	h.createNegotiationMessage(w, r, negotiation, db.NegotiationPartyBuyer, buyerSenderName)
}

// handleSellerNegotiationMessage appends a seller reply to one thread; the
// author line mirrors MessageBubble's "rep · supplier" example.
func (h *Handler) HandleSellerNegotiationMessage(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.SellerArea(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForSeller(w, r, claims)
	if !ok {
		return
	}

	h.createNegotiationMessage(w, r, negotiation, db.NegotiationPartySeller, sellerSenderName(negotiation))
}

// handleBuyerNegotiationProposal lets the buyer counter with its own price.
func (h *Handler) HandleBuyerNegotiationProposal(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForBuyer(w, r, claims)
	if !ok {
		return
	}

	h.createNegotiationProposal(w, r, negotiation, db.NegotiationPartyBuyer)
}

// handleSellerNegotiationProposal lets the seller offer or counter a price.
func (h *Handler) HandleSellerNegotiationProposal(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.SellerArea(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForSeller(w, r, claims)
	if !ok {
		return
	}

	h.createNegotiationProposal(w, r, negotiation, db.NegotiationPartySeller)
}

// handleBuyerProposalAccept accepts one pending seller proposal: it becomes
// accepted, every other pending proposal of the thread is rejected and the
// negotiation moves to agreed. The stored money fields stay untouched.
func (h *Handler) HandleBuyerProposalAccept(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	negotiation, ok := h.negotiationForBuyer(w, r, claims)
	if !ok {
		return
	}

	proposalID, err := strconv.ParseInt(r.PathValue("proposalId"), 10, 64)
	if err != nil || proposalID <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid proposal id")
		return
	}

	_, err = h.Store.AcceptNegotiationProposal(r.Context(), negotiation.ID, proposalID, time.Now().Unix())
	switch {
	case errors.Is(err, db.ErrNotFound):
		common.WriteError(w, http.StatusNotFound, "proposal not found")
		return
	case errors.Is(err, db.ErrProposalNotPending):
		common.WriteError(w, http.StatusConflict, "only a pending proposal can be accepted")
		return
	case errors.Is(err, db.ErrNotSellerProposal):
		common.WriteError(w, http.StatusConflict, "only a seller proposal can be accepted")
		return
	case err != nil:
		log.Printf("accept proposal %d of negotiation %d: %v", proposalID, negotiation.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not accept the proposal")
		return
	}

	h.writeNegotiationDetail(w, r, negotiation.ID)
}

// createNegotiationMessage validates and stores one bubble of either party.
func (h *Handler) createNegotiationMessage(w http.ResponseWriter, r *http.Request, negotiation db.Negotiation, role, senderName string) {
	var payload NegotiationMessagePayload
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	payload.Body = strings.TrimSpace(payload.Body)
	if fields := common.Collect([]common.FieldIssue{{Name: "body", Issue: common.RequireNotEmpty(payload.Body)}}); len(fields) > 0 {
		common.WriteValidation(w, fields)
		return
	}

	message, err := h.Store.CreateNegotiationMessage(
		r.Context(), negotiation.ID, role, senderName, payload.Body, time.Now().Unix(),
	)
	if err != nil {
		log.Printf("create message of negotiation %d: %v", negotiation.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not send the message")
		return
	}

	common.WriteJSON(w, http.StatusCreated, message)
}

// createNegotiationProposal validates and stores one pending offer of either
// party; the store moves the thread's last_offer_price to the offered price.
func (h *Handler) createNegotiationProposal(w http.ResponseWriter, r *http.Request, negotiation db.Negotiation, role string) {
	var payload NegotiationProposalPayload
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := common.Collect(payload.issues()); len(fields) > 0 {
		common.WriteValidation(w, fields)
		return
	}

	proposal, err := h.Store.CreateNegotiationProposal(
		r.Context(), negotiation.ID, role, payload.Price, payload.QuantityLabel, time.Now().Unix(),
	)
	if err != nil {
		log.Printf("create proposal of negotiation %d: %v", negotiation.ID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not send the proposal")
		return
	}

	common.WriteJSON(w, http.StatusCreated, proposal)
}

// writeNegotiationDetail answers with the freshly reloaded thread.
func (h *Handler) writeNegotiationDetail(w http.ResponseWriter, r *http.Request, id int64) {
	detail, err := h.Store.NegotiationDetail(r.Context(), id)
	if err != nil {
		log.Printf("reload negotiation %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the negotiation")
		return
	}

	common.WriteJSON(w, http.StatusOK, detail)
}

// negotiationForBuyer loads the thread named by the {id} path value and rejects
// callers that do not own it.
func (h *Handler) negotiationForBuyer(w http.ResponseWriter, r *http.Request, claims *auth.Claims) (db.Negotiation, bool) {
	negotiation, ok := h.negotiationFromPath(w, r)
	if !ok {
		return db.Negotiation{}, false
	}

	if negotiation.BuyerID != claims.UserID {
		common.WriteError(w, http.StatusForbidden, "the negotiation belongs to another account")
		return db.Negotiation{}, false
	}

	return negotiation, true
}

// negotiationForSeller is the mirror for the seller side: a thread of another
// seller, or one without a seller, answers 403.
func (h *Handler) negotiationForSeller(w http.ResponseWriter, r *http.Request, claims *auth.Claims) (db.Negotiation, bool) {
	negotiation, ok := h.negotiationFromPath(w, r)
	if !ok {
		return db.Negotiation{}, false
	}

	if negotiation.SellerID == nil || *negotiation.SellerID != claims.UserID {
		common.WriteError(w, http.StatusForbidden, "the negotiation belongs to another account")
		return db.Negotiation{}, false
	}

	return negotiation, true
}

// negotiationFromPath loads the thread of the {id} path value; unknown ids
// answer 404 and malformed ones 400.
func (h *Handler) negotiationFromPath(w http.ResponseWriter, r *http.Request) (db.Negotiation, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid negotiation id")
		return db.Negotiation{}, false
	}

	negotiation, err := h.Store.Negotiation(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "negotiation not found")
		return db.Negotiation{}, false
	}
	if err != nil {
		log.Printf("get negotiation %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the negotiation")
		return db.Negotiation{}, false
	}

	return negotiation, true
}

// sellerSenderName builds the author line of a seller bubble the way the chat
// example of the frontend does: "rep · supplier".
func sellerSenderName(negotiation db.Negotiation) string {
	return negotiation.RepName + " · " + negotiation.SupplierName
}

// normalize trims the free-text field of the payload before validation.
func (p *NegotiationProposalPayload) normalize() {
	p.QuantityLabel = strings.TrimSpace(p.QuantityLabel)
}

// issues reports the first problem of every field, in card order: the offered
// unit price and the volume it covers.
func (p NegotiationProposalPayload) issues() []common.FieldIssue {
	return []common.FieldIssue{
		{Name: "price", Issue: common.RequirePositiveAmount(p.Price)},
		{Name: "quantity_label", Issue: common.RequireNotEmpty(p.QuantityLabel)},
	}
}
