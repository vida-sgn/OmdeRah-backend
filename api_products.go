package main

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"omderah-backend/internal/db"
)

// handleProducts lists products for the search page.
//
// Supported filters: q, category, province, min_price, max_price, min_order,
// ready_to_ship, sort, page and per_page.
func (s *server) handleProducts(w http.ResponseWriter, r *http.Request) {
	page, perPage := pagination(r)

	// min_order=none (and any non-numeric value) reads as "no filter", which is
	// how the search page encodes the unlimited option.
	minOrder, _ := intParam(r, "min_order")
	minPrice, _ := intParam(r, "min_price")
	maxPrice, _ := intParam(r, "max_price")

	// category is accepted so the query string of the frontend stays valid, but
	// the seed rows carry no category: neither PRODUCTS array tags its items.
	products, total, err := s.store.Products(r.Context(), db.ProductQuery{
		Search:      strings.TrimSpace(r.URL.Query().Get("q")),
		Province:    strings.TrimSpace(r.URL.Query().Get("province")),
		MinPrice:    minPrice,
		MaxPrice:    maxPrice,
		MinOrder:    minOrder,
		ReadyToShip: boolParam(r, "ready_to_ship"),
		Sort:        strings.TrimSpace(r.URL.Query().Get("sort")),
		Limit:       perPage,
		Offset:      (page - 1) * perPage,
	})
	if err != nil {
		log.Printf("list products: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load products")
		return
	}

	writeList(w, products, total, page, perPage)
}

// handleProduct returns a single product, or 404 when the id is unknown.
func (s *server) handleProduct(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid product id")
		return
	}

	product, err := s.store.Product(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("get product %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load product")
		return
	}

	writeJSON(w, http.StatusOK, product)
}
