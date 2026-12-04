package suppliers

import (
	"errors"
	"log"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strconv"

	"omderah-backend/internal/db"
)

// Handler serves the suppliers HTTP endpoints.
type Handler struct {
	*common.Server
}

// New constructs a suppliers Handler.
func New(s *common.Server) *Handler {
	return &Handler{Server: s}
}

// handleSuppliers lists suppliers for the supply-side dashboard.
func (h *Handler) HandleSuppliers(w http.ResponseWriter, r *http.Request) {
	page, perPage := common.Pagination(r)

	suppliers, total, err := h.Store.Suppliers(r.Context(), perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list suppliers: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load suppliers")
		return
	}

	common.WriteList(w, suppliers, total, page, perPage)
}

// handleSupplier returns one supplier with its products, or 404 when the id is
// unknown.
func (h *Handler) HandleSupplier(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid supplier id")
		return
	}

	supplier, err := h.Store.Supplier(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "supplier not found")
		return
	}
	if err != nil {
		log.Printf("get supplier %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load supplier")
		return
	}

	common.WriteJSON(w, http.StatusOK, supplier)
}
