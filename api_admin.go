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

type adminSupplierStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type adminUserStatusRequest struct {
	IsActive *bool `json:"is_active"`
}

type adminProductStatusRequest struct {
	Status string `json:"status"`
}

type adminCreateCategoryRequest struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	SortOrder int    `json:"sort_order"`
}

type adminUpdateCategoryRequest struct {
	Slug      *string `json:"slug"`
	Title     *string `json:"title"`
	SortOrder *int    `json:"sort_order"`
}

func (s *server) handleAdminDashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.AdminDashboardStats(r.Context(), time.Now().Unix())
	if err != nil {
		log.Printf("admin dashboard: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load dashboard stats")
		return
	}

	writeJSON(w, http.StatusOK, stats)
}

func (s *server) handleAdminSuppliers(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !validRegistrationStatus(status) {
		writeError(w, http.StatusBadRequest, "invalid registration status filter")
		return
	}

	page, perPage := pagination(r)
	items, total, err := s.store.AdminListRegistrations(r.Context(), status, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list suppliers: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load suppliers")
		return
	}

	writeList(w, items, total, page, perPage)
}

func (s *server) handleAdminSupplier(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "supplier registration")
	if !ok {
		return
	}

	detail, err := s.store.Registration(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "supplier registration not found")
		return
	}
	if err != nil {
		log.Printf("admin get supplier %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load supplier registration")
		return
	}

	writeJSON(w, http.StatusOK, detail)
}

func (s *server) handleAdminSupplierStatus(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	id, ok := parsePositiveID(w, r, "supplier registration")
	if !ok {
		return
	}

	var payload adminSupplierStatusRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	status := strings.TrimSpace(payload.Status)
	switch status {
	case db.RegistrationUnderReview, db.RegistrationApproved, db.RegistrationRejected, db.RegistrationSuspended:
	default:
		writeError(w, http.StatusBadRequest, "status must be one of under_review, approved, rejected, suspended")
		return
	}

	detail, err := s.store.AdminUpdateRegistrationStatus(
		r.Context(),
		id,
		status,
		strings.TrimSpace(payload.Reason),
		claims.UserID,
		time.Now().Unix(),
	)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "supplier registration not found")
		return
	}
	if err != nil {
		log.Printf("admin update supplier %d status: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not update supplier status")
		return
	}

	writeJSON(w, http.StatusOK, detail)
}

func (s *server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	if role != "" && !auth.ValidAccountRole(role) {
		writeError(w, http.StatusBadRequest, "invalid role filter")
		return
	}

	var activeFilter *bool
	if rawActive := strings.TrimSpace(r.URL.Query().Get("is_active")); rawActive != "" {
		parsed, err := strconv.ParseBool(rawActive)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid is_active filter")
			return
		}
		activeFilter = &parsed
	}

	page, perPage := pagination(r)
	users, total, err := s.store.AdminListUsers(r.Context(), search, role, activeFilter, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list users: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load users")
		return
	}

	resp := make([]userResponse, 0, len(users))
	for _, u := range users {
		resp = append(resp, newUserResponse(u))
	}

	writeList(w, resp, total, page, perPage)
}

func (s *server) handleAdminUserStatus(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}

	id, ok := parsePositiveID(w, r, "user")
	if !ok {
		return
	}

	var payload adminUserStatusRequest
	if !decodeJSON(w, r, &payload) {
		return
	}
	if payload.IsActive == nil {
		writeError(w, http.StatusBadRequest, "is_active is required")
		return
	}

	if id == claims.UserID && !*payload.IsActive {
		writeError(w, http.StatusBadRequest, "cannot deactivate your own admin account")
		return
	}

	user, err := s.store.AdminSetUserActive(r.Context(), id, *payload.IsActive)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		log.Printf("admin update user %d active: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not update user status")
		return
	}

	writeJSON(w, http.StatusOK, newUserResponse(user))
}

func (s *server) handleAdminProducts(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !validProductStatus(status) {
		writeError(w, http.StatusBadRequest, "status must be one of pending, approved, hidden")
		return
	}

	page, perPage := pagination(r)
	products, total, err := s.store.Products(r.Context(), db.ProductQuery{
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
		writeError(w, http.StatusInternalServerError, "could not load products")
		return
	}

	writeList(w, products, total, page, perPage)
}

func (s *server) handleAdminProductStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "product")
	if !ok {
		return
	}

	var payload adminProductStatusRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	status := strings.TrimSpace(payload.Status)
	if !validProductStatus(status) {
		writeError(w, http.StatusBadRequest, "status must be one of pending, approved, hidden")
		return
	}

	product, err := s.store.AdminUpdateProductStatus(r.Context(), id, status)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("admin update product %d status: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not update product status")
		return
	}

	writeJSON(w, http.StatusOK, product)
}

func (s *server) handleAdminDeleteProduct(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "product")
	if !ok {
		return
	}

	err := s.store.AdminDeleteProduct(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		log.Printf("admin delete product %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not delete product")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleAdminCreateCategory(w http.ResponseWriter, r *http.Request) {
	var payload adminCreateCategoryRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	slug := strings.TrimSpace(payload.Slug)
	title := strings.TrimSpace(payload.Title)
	if slug == "" || title == "" {
		writeError(w, http.StatusBadRequest, "slug and title are required")
		return
	}

	category, err := s.store.CreateCategory(r.Context(), slug, title, payload.SortOrder)
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "category slug already exists")
		return
	}
	if err != nil {
		log.Printf("admin create category: %v", err)
		writeError(w, http.StatusInternalServerError, "could not create category")
		return
	}

	writeJSON(w, http.StatusCreated, category)
}

func (s *server) handleAdminUpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "category")
	if !ok {
		return
	}

	var payload adminUpdateCategoryRequest
	if !decodeJSON(w, r, &payload) {
		return
	}

	if payload.Slug == nil && payload.Title == nil && payload.SortOrder == nil {
		writeError(w, http.StatusBadRequest, "at least one field must be provided")
		return
	}
	if payload.Slug != nil {
		trimmed := strings.TrimSpace(*payload.Slug)
		if trimmed == "" {
			writeError(w, http.StatusBadRequest, "slug cannot be empty")
			return
		}
		payload.Slug = &trimmed
	}
	if payload.Title != nil {
		trimmed := strings.TrimSpace(*payload.Title)
		if trimmed == "" {
			writeError(w, http.StatusBadRequest, "title cannot be empty")
			return
		}
		payload.Title = &trimmed
	}

	category, err := s.store.UpdateCategory(r.Context(), id, payload.Slug, payload.Title, payload.SortOrder)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "category not found")
		return
	}
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "category slug already exists")
		return
	}
	if err != nil {
		log.Printf("admin update category %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not update category")
		return
	}

	writeJSON(w, http.StatusOK, category)
}

func (s *server) handleAdminDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r, "category")
	if !ok {
		return
	}

	err := s.store.DeleteCategory(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "category not found")
		return
	}
	if err != nil {
		log.Printf("admin delete category %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not delete category")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleAdminOrders(w http.ResponseWriter, r *http.Request) {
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
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	orders, total, err := s.store.AdminListOrders(r.Context(), status, search, from, to, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list orders: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load orders")
		return
	}

	writeList(w, orders, total, page, perPage)
}

func (s *server) handleAdminBuyRequests(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	page, perPage := pagination(r)

	items, total, err := s.store.AdminListBuyRequests(r.Context(), status, search, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("admin list buy requests: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load buy requests")
		return
	}

	writeList(w, items, total, page, perPage)
}

func parsePositiveID(w http.ResponseWriter, r *http.Request, resource string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid "+resource+" id")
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
