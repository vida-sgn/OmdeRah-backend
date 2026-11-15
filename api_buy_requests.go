package main

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"omderah-backend/internal/auth"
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
func (s *server) handleBuyRequests(w http.ResponseWriter, r *http.Request) {
	page, perPage := pagination(r)

	requests, total, err := s.store.BuyRequests(r.Context(), perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list buy requests: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load buy requests")
		return
	}

	writeList(w, requests, total, page, perPage)
}

// handleCreateBuyRequest publishes one request for the calling buyer.
func (s *server) handleCreateBuyRequest(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.buyerOnly(w, r)
	if !ok {
		return
	}

	var payload buyerRequestPayload
	if !decodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := collect(payload.issues()); len(fields) > 0 {
		writeValidation(w, fields)
		return
	}

	request, err := s.store.CreateBuyRequest(r.Context(), claims.UserID, db.BuyRequestFields{
		Title:       payload.Title,
		Category:    payload.Category,
		AmountLabel: payload.AmountLabel,
		City:        payload.City,
		IsUrgent:    payload.IsUrgent,
	}, time.Now().Unix())
	if err != nil {
		log.Printf("create buy request for user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not publish the request")
		return
	}

	writeJSON(w, http.StatusCreated, request)
}

// handleMyBuyRequests lists the requests published by the caller.
func (s *server) handleMyBuyRequests(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.buyerOnly(w, r)
	if !ok {
		return
	}

	page, perPage := pagination(r)

	requests, total, err := s.store.BuyRequestsByBuyer(r.Context(), claims.UserID, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list buy requests of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load buy requests")
		return
	}

	writeList(w, requests, total, page, perPage)
}

// handleMyBuyRequest returns one request of the caller; a request of another
// account is rejected with 403.
func (s *server) handleMyBuyRequest(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.buyerOnly(w, r)
	if !ok {
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid buy request id")
		return
	}

	request, err := s.store.BuyRequest(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "buy request not found")
		return
	}
	if err != nil {
		log.Printf("get buy request %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load the buy request")
		return
	}

	if request.BuyerID != claims.UserID {
		writeError(w, http.StatusForbidden, "the buy request belongs to another account")
		return
	}

	writeJSON(w, http.StatusOK, request)
}

// buyerOnly rejects callers that are not buyers: the buy requests and the
// orders belong to the buyer dashboard.
func (s *server) buyerOnly(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return nil, false
	}

	if claims.Role != auth.RoleBuyer {
		writeError(w, http.StatusForbidden, "only buyer accounts can use the buyer area")
		return nil, false
	}

	return claims, true
}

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
func (p buyerRequestPayload) issues() []fieldIssue {
	return []fieldIssue{
		{"title", requireAtLeast(p.Title, 3)},
		{"amount_label", requireNotEmpty(p.AmountLabel)},
		{"city", requireAtLeast(p.City, 2)},
	}
}
