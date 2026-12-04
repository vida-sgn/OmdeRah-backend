package admin

import (
	"errors"
	"log"
	"net/http"
	authhandler "omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/common"
	"strconv"
	"strings"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

// Handler serves the admin HTTP endpoints.
type Handler struct {
	*common.Server
}

// New constructs a admin Handler.
func New(s *common.Server) *Handler {
	return &Handler{Server: s}
}

type AdminSupplierStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type AdminUserStatusRequest struct {
	IsActive *bool `json:"is_active"`
}

type AdminProductStatusRequest struct {
	Status string `json:"status"`
}

type AdminCreateCategoryRequest struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	SortOrder int    `json:"sort_order"`
}

type AdminUpdateCategoryRequest struct {
	Slug      *string `json:"slug"`
	Title     *string `json:"title"`
	SortOrder *int    `json:"sort_order"`
}

func (h *Handler) HandleAdminDashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := h.Store.AdminDashboardStats(r.Context(), time.Now().Unix())
	if err != nil {
		log.Printf("admin dashboard: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load dashboard stats")
		return
	}

	common.WriteJSON(w, http.StatusOK, stats)
}

func (h *Handler) HandleAdminSuppliers(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !validRegistrationStatus(status) {
		common.WriteError(w, http.StatusBadRequest, "invalid registration status filter")
		return
	}

	page, perPage := common.Pagination(r)
	items, total, err := h.Store.AdminListRegistrations(r.Context(), status, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list suppliers: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load suppliers")
		return
	}

	common.WriteList(w, items, total, page, perPage)
}

func (h *Handler) HandleAdminSupplier(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "supplier registration")
	if !ok {
		return
	}

	detail, err := h.Store.Registration(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "supplier registration not found")
		return
	}
	if err != nil {
		log.Printf("admin get supplier %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load supplier registration")
		return
	}

	common.WriteJSON(w, http.StatusOK, detail)
}

func (h *Handler) HandleAdminSupplierStatus(w http.ResponseWriter, r *http.Request) {
	claims, ok := common.ClaimsFrom(r.Context())
	if !ok {
		common.WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	id, ok := parsePositiveID(w, r, "supplier registration")
	if !ok {
		return
	}

	var payload AdminSupplierStatusRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	status := strings.TrimSpace(payload.Status)
	switch status {
	case db.RegistrationUnderReview, db.RegistrationApproved, db.RegistrationRejected, db.RegistrationSuspended:
	default:
		common.WriteError(w, http.StatusBadRequest, "status must be one of under_review, approved, rejected, suspended")
		return
	}

	detail, err := h.Store.AdminUpdateRegistrationStatus(
		r.Context(),
		id,
		status,
		strings.TrimSpace(payload.Reason),
		claims.UserID,
		time.Now().Unix(),
	)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "supplier registration not found")
		return
	}
	if err != nil {
		log.Printf("admin update supplier %d status: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not update supplier status")
		return
	}

	common.WriteJSON(w, http.StatusOK, detail)
}

func (h *Handler) HandleAdminUsers(w http.ResponseWriter, r *http.Request) {
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	if role != "" && !auth.ValidAccountRole(role) {
		common.WriteError(w, http.StatusBadRequest, "invalid role filter")
		return
	}

	var activeFilter *bool
	if rawActive := strings.TrimSpace(r.URL.Query().Get("is_active")); rawActive != "" {
		parsed, err := strconv.ParseBool(rawActive)
		if err != nil {
			common.WriteError(w, http.StatusBadRequest, "invalid is_active filter")
			return
		}
		activeFilter = &parsed
	}

	page, perPage := common.Pagination(r)
	users, total, err := h.Store.AdminListUsers(r.Context(), search, role, activeFilter, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list users: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load users")
		return
	}

	resp := make([]authhandler.UserResponse, 0, len(users))
	for _, u := range users {
		resp = append(resp, authhandler.NewUserResponse(u))
	}

	common.WriteList(w, resp, total, page, perPage)
}

func (h *Handler) HandleAdminUserStatus(w http.ResponseWriter, r *http.Request) {
	claims, ok := common.ClaimsFrom(r.Context())
	if !ok {
		common.WriteError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	id, ok := parsePositiveID(w, r, "user")
	if !ok {
		return
	}

	var payload AdminUserStatusRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}
	if payload.IsActive == nil {
		common.WriteError(w, http.StatusBadRequest, "is_active is required")
		return
	}

	if id == claims.UserID && !*payload.IsActive {
		common.WriteError(w, http.StatusBadRequest, "cannot deactivate your own admin account")
		return
	}

	user, err := h.Store.AdminSetUserActive(r.Context(), id, *payload.IsActive)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		log.Printf("admin update user %d active: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not update user status")
		return
	}

	common.WriteJSON(w, http.StatusOK, authhandler.NewUserResponse(user))
}

func (h *Handler) HandleAdminProducts(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !validProductStatus(status) {
		common.WriteError(w, http.StatusBadRequest, "status must be one of pending, approved, hidden")
		return
	}

	page, perPage := common.Pagination(r)
	products, total, err := h.Store.Products(r.Context(), db.ProductQuery{
		Search:             strings.TrimSpace(r.URL.Query().Get("q")),
		Category:           strings.TrimSpace(r.URL.Query().Get("category")),
		Status:             status,
		IncludeAllStatuses: true,
		Sort:               strings.TrimSpace(r.URL.Query().Get("sort")),
		Limit:              perPage,
		Offset:             (page - 1) * perPage,
	})
	if err != nil {
		log.Printf("admin list products: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load products")
		return
	}

	common.WriteList(w, products, total, page, perPage)
}

func (h *Handler) HandleAdminProductStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "product")
	if !ok {
		return
	}

	var payload AdminProductStatusRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	status := strings.TrimSpace(payload.Status)
	if !validProductStatus(status) {
		common.WriteError(w, http.StatusBadRequest, "status must be one of pending, approved, hidden")
		return
	}

	product, err := h.Store.AdminUpdateProductStatus(r.Context(), id, status)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("admin update product %d status: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not update product status")
		return
	}

	common.WriteJSON(w, http.StatusOK, product)
}

func (h *Handler) HandleAdminDeleteProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "product")
	if !ok {
		return
	}

	err := h.Store.AdminDeleteProduct(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("admin delete product %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not delete product")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) HandleAdminCreateCategory(w http.ResponseWriter, r *http.Request) {
	var payload AdminCreateCategoryRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	slug := strings.TrimSpace(payload.Slug)
	title := strings.TrimSpace(payload.Title)
	if slug == "" || title == "" {
		common.WriteError(w, http.StatusBadRequest, "slug and title are required")
		return
	}

	category, err := h.Store.CreateCategory(r.Context(), slug, title, payload.SortOrder)
	if errors.Is(err, db.ErrConflict) {
		common.WriteError(w, http.StatusConflict, "category slug already exists")
		return
	}
	if err != nil {
		log.Printf("admin create category: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not create category")
		return
	}

	common.WriteJSON(w, http.StatusCreated, category)
}

func (h *Handler) HandleAdminUpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "category")
	if !ok {
		return
	}

	var payload AdminUpdateCategoryRequest
	if !common.DecodeJSON(w, r, &payload) {
		return
	}

	if payload.Slug == nil && payload.Title == nil && payload.SortOrder == nil {
		common.WriteError(w, http.StatusBadRequest, "at least one field must be provided")
		return
	}
	if payload.Slug != nil {
		trimmed := strings.TrimSpace(*payload.Slug)
		if trimmed == "" {
			common.WriteError(w, http.StatusBadRequest, "slug cannot be empty")
			return
		}
		payload.Slug = &trimmed
	}
	if payload.Title != nil {
		trimmed := strings.TrimSpace(*payload.Title)
		if trimmed == "" {
			common.WriteError(w, http.StatusBadRequest, "title cannot be empty")
			return
		}
		payload.Title = &trimmed
	}

	category, err := h.Store.UpdateCategory(r.Context(), id, payload.Slug, payload.Title, payload.SortOrder)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "category not found")
		return
	}
	if errors.Is(err, db.ErrConflict) {
		common.WriteError(w, http.StatusConflict, "category slug already exists")
		return
	}
	if err != nil {
		log.Printf("admin update category %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not update category")
		return
	}

	common.WriteJSON(w, http.StatusOK, category)
}

func (h *Handler) HandleAdminDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "category")
	if !ok {
		return
	}

	err := h.Store.DeleteCategory(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		common.WriteError(w, http.StatusNotFound, "category not found")
		return
	}
	if err != nil {
		log.Printf("admin delete category %d: %v", id, err)
		common.WriteError(w, http.StatusInternalServerError, "could not delete category")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) HandleAdminOrders(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !db.ValidOrderStatus(status) {
		common.WriteError(w, http.StatusBadRequest, "status must be one of producing, loaded, transit, delivered")
		return
	}

	from, to, ok := common.DateRange(w, r)
	if !ok {
		return
	}

	page, perPage := common.Pagination(r)
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	orders, total, err := h.Store.AdminListOrders(r.Context(), status, search, from, to, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list orders: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load orders")
		return
	}

	common.WriteList(w, orders, total, page, perPage)
}

func (h *Handler) HandleAdminBuyRequests(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	page, perPage := common.Pagination(r)

	items, total, err := h.Store.AdminListBuyRequests(r.Context(), status, search, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list buy requests: %v", err)
		common.WriteError(w, http.StatusInternalServerError, "could not load buy requests")
		return
	}

	common.WriteList(w, items, total, page, perPage)
}

func parsePositiveID(w http.ResponseWriter, r *http.Request, resource string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		common.WriteError(w, http.StatusBadRequest, "invalid "+resource+" id")
		return 0, false
	}
	return id, true
}

func validRegistrationStatus(status string) bool {
	switch status {
	case db.RegistrationDraft, db.RegistrationSubmitted, db.RegistrationUnderReview,
		db.RegistrationApproved, db.RegistrationRejected, db.RegistrationSuspended:
		return true
	default:
		return false
	}
}

func validProductStatus(status string) bool {
	switch status {
	case db.ProductStatusPending, db.ProductStatusApproved, db.ProductStatusHidden:
		return true
	default:
		return false
	}
}
