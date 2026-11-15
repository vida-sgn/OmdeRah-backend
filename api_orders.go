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

// buyerOrderPayload is the body of POST /api/buyer/orders: the agreed
// negotiation the order is placed from. Every other field of the order is
// copied from that thread on the server, so a client can not reprice a deal.
type buyerOrderPayload struct {
	NegotiationID int64 `json:"negotiation_id"`
}

// sellerOrderPayload is the body of PATCH /api/seller/orders/{id}: the stage the
// order moves to.
type sellerOrderPayload struct {
	Status string `json:"status"`
}

// handleMyOrders lists the orders of the calling buyer. ?status= keeps one
// delivery stage (producing, loaded, transit, delivered); ?from= and ?to= narrow
// the list to a closed interval of unix seconds, the shape of Order.CreatedAt.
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

	from, to, ok := dateRange(w, r)
	if !ok {
		return
	}

	page, perPage := pagination(r)

	orders, total, err := s.store.Orders(r.Context(), db.OrderQuery{
		BuyerID: claims.UserID,
		Status:  status,
		From:    from,
		To:      to,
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

// handleCreateBuyerOrder places the order of an agreed negotiation for the
// calling buyer: the thread must be its own, agreed and still without an order.
// Every money and label field is copied from the thread, the status starts at
// producing and the order number continues the seed sequence.
func (s *server) handleCreateBuyerOrder(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.buyerOnly(w, r)
	if !ok {
		return
	}

	var payload buyerOrderPayload
	if !decodeJSON(w, r, &payload) {
		return
	}

	if payload.NegotiationID <= 0 {
		writeValidation(w, map[string]string{"negotiation_id": "is required"})
		return
	}

	negotiation, err := s.store.Negotiation(r.Context(), payload.NegotiationID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "negotiation not found")
		return
	}
	if err != nil {
		log.Printf("create order: load negotiation %d: %v", payload.NegotiationID, err)
		writeError(w, http.StatusInternalServerError, "could not load the negotiation")
		return
	}

	if negotiation.BuyerID != claims.UserID {
		writeError(w, http.StatusForbidden, "the negotiation belongs to another account")
		return
	}

	if negotiation.Status != db.NegotiationAgreed {
		writeError(w, http.StatusConflict, "only an agreed negotiation can be ordered")
		return
	}

	_, err = s.store.OrderByNegotiation(r.Context(), negotiation.ID)
	switch {
	case err == nil:
		writeError(w, http.StatusConflict, "an order already exists for this negotiation")
		return
	case !errors.Is(err, db.ErrNotFound):
		log.Printf("create order: check negotiation %d: %v", negotiation.ID, err)
		writeError(w, http.StatusInternalServerError, "could not check the order of the negotiation")
		return
	}

	order, err := s.store.CreateOrder(r.Context(), db.NewOrder{
		NegotiationID:    negotiation.ID,
		BuyerID:          claims.UserID,
		ProductID:        negotiation.ProductID,
		ProductTitle:     negotiation.ProductTitle,
		UnitPrice:        negotiation.LastOfferPrice,
		ImageURL:         negotiation.ImageURL,
		SupplierName:     negotiation.SupplierName,
		SupplierLocation: negotiation.Location,
		QuantityLabel:    negotiation.UnitWeightLabel,
		TotalPrice:       negotiation.FinalAmount,
		CreatedAt:        time.Now().Unix(),
	})
	if err != nil {
		log.Printf("create order of negotiation %d: %v", negotiation.ID, err)
		writeError(w, http.StatusInternalServerError, "could not create the order")
		return
	}

	writeJSON(w, http.StatusCreated, order)
}

// handleSellerOrders lists the orders of the caller's legal entity: orders keep
// the supplier name denormalised, so they are matched on the legal name of the
// seller's supplier dossier — like the dashboard's total_orders count. A seller
// without a dossier holds no orders and receives an empty page.
func (s *server) handleSellerOrders(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerArea(w, r)
	if !ok {
		return
	}

	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !db.ValidOrderStatus(status) {
		writeError(w, http.StatusBadRequest, "status must be one of producing, loaded, transit, delivered")
		return
	}

	from, to, ok := dateRange(w, r)
	if !ok {
		return
	}

	page, perPage := pagination(r)

	registration, err := s.store.RegistrationByUser(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeList(w, []db.Order{}, 0, page, perPage)
		return
	}
	if err != nil {
		log.Printf("list orders: load registration of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the orders")
		return
	}

	orders, total, err := s.store.Orders(r.Context(), db.OrderQuery{
		SupplierName: registration.LegalName,
		Status:       status,
		From:         from,
		To:           to,
		Limit:        perPage,
		Offset:       (page - 1) * perPage,
	})
	if err != nil {
		log.Printf("list orders of supplier %q: %v", registration.LegalName, err)
		writeError(w, http.StatusInternalServerError, "could not load the orders")
		return
	}

	writeList(w, orders, total, page, perPage)
}

// handleSellerOrderStatus moves one order of the caller's legal entity one stage
// forward: producing → loaded → transit → delivered. Any other target — a
// skipped stage, a backwards move or the current stage — answers 409.
func (s *server) handleSellerOrderStatus(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerArea(w, r)
	if !ok {
		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid order id")
		return
	}

	var payload sellerOrderPayload
	if !decodeJSON(w, r, &payload) {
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

	if !s.ownsOrder(w, r, claims, order) {
		return
	}

	next, hasNext := db.NextOrderStatus(order.Status)
	if !hasNext {
		writeError(w, http.StatusConflict, "the order is already delivered")
		return
	}
	if strings.TrimSpace(payload.Status) != next {
		writeError(w, http.StatusConflict, "an order can only move to the next stage ("+next+")")
		return
	}

	updated, err := s.store.UpdateOrderStatus(r.Context(), order.ID, next)
	if err != nil {
		log.Printf("update status of order %d: %v", order.ID, err)
		writeError(w, http.StatusInternalServerError, "could not update the order")
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

// dateRange reads the from/to query parameters shared by both order lists. The
// bounds are unix seconds — the shape Order.CreatedAt is returned in — and the
// interval they describe is closed, so an order created exactly on a bound is
// kept. A malformed value answers 400 and ok=false; an absent bound stays 0 and
// leaves that side unbounded.
func dateRange(w http.ResponseWriter, r *http.Request) (from, to int64, ok bool) {
	for _, param := range []struct {
		name   string
		target *int64
	}{
		{"from", &from},
		{"to", &to},
	} {
		raw := strings.TrimSpace(r.URL.Query().Get(param.name))
		if raw == "" {
			continue
		}

		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			writeError(w, http.StatusBadRequest, param.name+" must be unix seconds")
			return 0, 0, false
		}

		*param.target = value
	}

	return from, to, true
}

// ownsOrder reports whether the order belongs to the caller's legal entity. A
// seller without a supplier dossier owns no order, so it answers 403 like a
// seller of another shop.
func (s *server) ownsOrder(w http.ResponseWriter, r *http.Request, claims *auth.Claims, order db.Order) bool {
	registration, err := s.store.RegistrationByUser(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusForbidden, "the order belongs to another supplier")
		return false
	}
	if err != nil {
		log.Printf("check order %d: load registration of user %d: %v", order.ID, claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the registration")
		return false
	}

	if registration.LegalName != order.SupplierName {
		writeError(w, http.StatusForbidden, "the order belongs to another supplier")
		return false
	}

	return true
}
