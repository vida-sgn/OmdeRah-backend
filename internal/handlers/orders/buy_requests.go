package orders

import (
	"errors"
	"log"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strconv"
	"strings"
	"time"

	"omderah-backend/internal/db"
)

// buyerRequestPayload is the body of POST /api/buyer/requests. The buyer
// dashboard publishes a request from one free-text input ("کالا، مقدار و مقصد
// را بنویسید…"), which POST splits into the fields the BuyRequest type of the
// home page already carries; `is_urgent` selects the status label, and the offer
// count is never client input.
type buyerRequestPayload struct {
	Title       string `json:"title"`
	Category    string `json:"category"`
	AmountLabel string `json:"amount_label"`
	City        string `json:"city"`
	IsUrgent    bool   `json:"is_urgent"`
}

// handleBuyRequests lists every published request; it is public, like the
// product list of the home page.
func (h *Handler) HandleBuyRequests(w http.ResponseWriter, r *http.Request) {
	page, perPage := common.Pagination(r)

	requests, total, err := h.Store.BuyRequests(r.Context(), perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list buy requests: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load buy requests")
		return
	}

	common.WriteList(w, requests, total, page, perPage)
}

// handleCreateBuyRequest publishes one request for the calling buyer.
func (h *Handler) HandleCreateBuyRequest(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	var payload buyerRequestPayload
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := common.Collect(payload.issues()); len(fields) > 0 {
		common.WriteValidation(w, fields)
		return
	}

	request, err := h.Store.CreateBuyRequest(r.Context(), claims.UserID, db.BuyRequestFields{
		Title:       payload.Title,
		Category:    payload.Category,
		AmountLabel: payload.AmountLabel,
		City:        payload.City,
		IsUrgent:    payload.IsUrgent,
	}, time.Now().Unix())
	if err != nil {
		log.Printf("create buy request for user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not publish the request")
		return
	}

	common.WriteJSON(w, http.StatusCreated, request)
}

// handleMyBuyRequests lists the requests published by the caller.
func (h *Handler) HandleMyBuyRequests(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	page, perPage := common.Pagination(r)

	requests, total, err := h.Store.BuyRequestsByBuyer(r.Context(), claims.UserID, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list buy requests of user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load buy requests")
		return
	}

	common.WriteList(w, requests, total, page, perPage)
}

// handleMyBuyRequest returns one request of the caller; a request of another
// account is rejected with 403.
func (h *Handler) HandleMyBuyRequest(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid buy request id")
		return
	}

	request, err := h.Store.BuyRequest(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "buy request not found")
		return
	}
	if err != nil {
		log.Printf("get buy request %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the buy request")
		return
	}

	if request.BuyerID != claims.UserID {
		common.WriteError(w, http.StatusForbidden, "the buy request belongs to another account")
		return
	}

	common.WriteJSON(w, http.StatusOK, request)
}

// buyerOnly rejects callers that are not buyers: the buy requests and the
// orders belong to the buyer dashboard.

// normalize trims the text fields of the payload before validation.
func (p *buyerRequestPayload) normalize() {
	p.Title = strings.TrimSpace(p.Title)
	p.Category = strings.TrimSpace(p.Category)
	p.AmountLabel = strings.TrimSpace(p.AmountLabel)
	p.City = strings.TrimSpace(p.City)
}

// issues reports the first problem of every field, in form order: the cargo text
// of the dashboard input, its amount (مقدار) and its destination (مقصد) are
// required, the category is optional.
func (p buyerRequestPayload) issues() []common.FieldIssue {
	return []common.FieldIssue{
		{Name: "title", Issue: common.RequireAtLeast(p.Title, 3)},
		{Name: "amount_label", Issue: common.RequireNotEmpty(p.AmountLabel)},
		{Name: "city", Issue: common.RequireAtLeast(p.City, 2)},
	}
}
