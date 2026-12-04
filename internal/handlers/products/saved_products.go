package products

import (
	"errors"
	"log"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strconv"
	"time"

	"omderah-backend/internal/db"
)

// SavedProductPayload is the body of POST /api/buyer/saved-products: the
// product the bookmark button of the product page points at.
type SavedProductPayload struct {
	ProductID int64 `json:"product_id"`
}

// handleSavedProducts lists the bookmarks of the calling buyer, newest first, in
// the pagination envelope of the other list endpoints.
func (h *Handler) HandleSavedProducts(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	page, perPage := common.Pagination(r)

	saved, total, err := h.Store.SavedProducts(r.Context(), claims.UserID, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list saved products of user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the saved products")
		return
	}

	common.WriteList(w, saved, total, page, perPage)
}

// handleSaveProduct bookmarks one product for the calling buyer: 404 for an
// unknown product and 409 when it is already saved, because a bookmark is a
// single row per (buyer, product) pair.
func (h *Handler) HandleSaveProduct(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	var payload SavedProductPayload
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
		log.Printf("save product %d for user %d: %v", payload.ProductID, claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the product")
		return
	}

	saved, stored, err := h.Store.SaveProduct(r.Context(), claims.UserID, product.ID, time.Now().Unix())
	if err != nil {
		log.Printf("save product %d for user %d: %v", product.ID, claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not save the product")
		return
	}
	if !stored {
		common.WriteError(w, http.StatusConflict, "the product is already saved")
		return
	}

	common.WriteJSON(w, http.StatusCreated, saved)
}

// handleUnsaveProduct removes one bookmark. A product the buyer never saved (or
// one that no longer exists) answers 404, because the row to delete is the
// bookmark, not the catalogue entry.
func (h *Handler) HandleUnsaveProduct(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.BuyerOnly(w, r)
	if !ok {
		return
	}

	productID, err := strconv.ParseInt(r.PathValue("product_id"), 10, 64)
	if err != nil || productID <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid product id")
		return
	}

	removed, err := h.Store.RemoveSavedProduct(r.Context(), claims.UserID, productID)
	if err != nil {
		log.Printf("remove saved product %d of user %d: %v", productID, claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not remove the saved product")
		return
	}
	if !removed {
		common.WriteError(w, http.StatusNotFound, "the product is not saved")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
