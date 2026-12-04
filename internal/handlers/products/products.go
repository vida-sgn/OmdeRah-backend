package products

import (
	"errors"
	"log"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strconv"
	"strings"

	"omderah-backend/internal/db"
)

// Handler serves the products HTTP endpoints.
type Handler struct {
	*common.Server
}

// New constructs a products Handler.
func New(s *common.Server) *Handler {
	return &Handler{Server: s}
}

// handleProducts lists products for the search page.
//
// Supported filters: q, category, province, min_price, max_price, min_order,
// ready_to_ship, sort, page and per_page. category matches the title of one
// GET /api/categories row exactly; an unknown value is simply an empty page.
func (h *Handler) HandleProducts(w http.ResponseWriter, r *http.Request) {
	page, perPage := common.Pagination(r)

	// min_order=none (and any non-numeric value) reads as "no filter", which is
	// how the search page encodes the unlimited option.
	minOrder, _ := common.IntParam(r, "min_order")
	minPrice, _ := common.IntParam(r, "min_price")
	maxPrice, _ := common.IntParam(r, "max_price")

	products, total, err := h.Store.Products(r.Context(), db.ProductQuery{
		Search:      strings.TrimSpace(r.URL.Query().Get("q")),
		Category:    strings.TrimSpace(r.URL.Query().Get("category")),
		Province:    strings.TrimSpace(r.URL.Query().Get("province")),
		MinPrice:    minPrice,
		MaxPrice:    maxPrice,
		MinOrder:    minOrder,
		ReadyToShip: common.BoolParam(r, "ready_to_ship"),
		Sort:        strings.TrimSpace(r.URL.Query().Get("sort")),
		Limit:       perPage,
		Offset:      (page - 1) * perPage,
	})
	if err != nil {
		log.Printf("list products: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load products")
		return
	}

	common.WriteList(w, products, total, page, perPage)
}

// handleProductFacets returns the live filter counts of the search page: how
// many products carry each province and each category of the catalogue.
func (h *Handler) HandleProductFacets(w http.ResponseWriter, r *http.Request) {
	facets, err := h.Store.ProductFacets(r.Context())
	if err != nil {
		log.Printf("list product facets: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the facets")
		return
	}

	common.WriteJSON(w, http.StatusOK, facets)
}

// handleProduct returns a single product, or 404 when the id is unknown.
func (h *Handler) HandleProduct(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid product id")
		return
	}

	product, err := h.Store.Product(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) || (err == nil && product.Status != db.ProductStatusApproved) {
		common.WriteError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("get product %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load product")
		return
	}

	common.WriteJSON(w, http.StatusOK, product)
}
