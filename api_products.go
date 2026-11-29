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
// ready_to_ship, sort, page and per_page. category matches the title of one
// GET /api/categories row exactly; an unknown value is simply an empty page.
func (s *server) handleProducts(w http.ResponseWriter, r *http.Request) {
	page, perPage := pagination(r)

	// min_order=none (and any non-numeric value) reads as "no filter", which is
	// how the search page encodes the unlimited option.
	minOrder, _ := intParam(r, "min_order")
	minPrice, _ := intParam(r, "min_price")
	maxPrice, _ := intParam(r, "max_price")

	products, total, err := s.store.Products(r.Context(), db.ProductQuery{
		Search:      strings.TrimSpace(r.URL.Query().Get("q")),
		Category:    strings.TrimSpace(r.URL.Query().Get("category")),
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

// handleProductFacets returns the live filter counts of the search page: how
// many products carry each province and each category of the catalogue.
func (s *server) handleProductFacets(w http.ResponseWriter, r *http.Request) {
	facets, err := s.store.ProductFacets(r.Context())
	if err != nil {
		log.Printf("list product facets: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load the facets")
		return
	}

	writeJSON(w, http.StatusOK, facets)
}

// handleProduct returns a single product, or 404 when the id is unknown.
func (s *server) handleProduct(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid product id")
		return
	}

	product, err := s.store.Product(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) || (err == nil && product.Status != db.ProductStatusApproved) {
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
