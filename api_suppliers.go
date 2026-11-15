package main

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"omderah-backend/internal/db"
)

// handleSuppliers lists suppliers for the supply-side dashboard.
func (s *server) handleSuppliers(w http.ResponseWriter, r *http.Request) {
	page, perPage := pagination(r)

	suppliers, total, err := s.store.Suppliers(r.Context(), perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list suppliers: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load suppliers")
		return
	}

	writeList(w, suppliers, total, page, perPage)
}

// handleSupplier returns one supplier with its products, or 404 when the id is
// unknown.
func (s *server) handleSupplier(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid supplier id")
		return
	}

	supplier, err := s.store.Supplier(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "supplier not found")
		return
	}
	if err != nil {
		log.Printf("get supplier %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load supplier")
		return
	}

	writeJSON(w, http.StatusOK, supplier)
}
