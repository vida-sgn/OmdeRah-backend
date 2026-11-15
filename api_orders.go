package main

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"omderah-backend/internal/db"
)

// handleMyOrders lists the orders of the calling buyer. ?status= keeps one
// delivery stage (producing, loaded, transit, delivered); orders are read-only
// in this step, so there is no transition route yet.
func (s *server) handleMyOrders(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.buyerOnly(w, r)
	if !ok {
		return
	}

	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !db.ValidOrderStatus(status) {
		writeError(w, http.StatusBadRequest, "status must be one of producing, loaded, transit, delivered")
		return
	}

	page, perPage := pagination(r)

	orders, total, err := s.store.Orders(r.Context(), db.OrderQuery{
		BuyerID: claims.UserID,
		Status:  status,
		Limit:   perPage,
		Offset:  (page - 1) * perPage,
	})
	if err != nil {
		log.Printf("list orders of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load orders")
		return
	}

	writeList(w, orders, total, page, perPage)
}

// handleMyOrder returns one order of the caller; an order of another account is
// rejected with 403.
func (s *server) handleMyOrder(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.buyerOnly(w, r)
	if !ok {
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid order id")
		return
	}

	order, err := s.store.Order(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "order not found")
		return
	}
	if err != nil {
		log.Printf("get order %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load the order")
		return
	}

	if order.BuyerID != claims.UserID {
		writeError(w, http.StatusForbidden, "the order belongs to another account")
		return
	}

	writeJSON(w, http.StatusOK, order)
}
