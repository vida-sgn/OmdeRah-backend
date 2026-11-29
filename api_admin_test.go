package main

import (
	"fmt"
	"net/http"
	"testing"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

func TestAdminRBACEnforcement(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()
	seller := ts.freshSeller()
	admin := ts.freshAdmin()

	adminRoutes := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/admin/dashboard", nil},
		{http.MethodGet, "/api/admin/suppliers", nil},
		{http.MethodGet, "/api/admin/suppliers/1", nil},
		{http.MethodPatch, "/api/admin/suppliers/1/status", adminSupplierStatusRequest{Status: "approved"}},
		{http.MethodGet, "/api/admin/users", nil},
		{http.MethodPatch, "/api/admin/users/1/status", map[string]any{"is_active": true}},
		{http.MethodGet, "/api/admin/products", nil},
		{http.MethodPatch, "/api/admin/products/1/status", adminProductStatusRequest{Status: "approved"}},
		{http.MethodPost, "/api/admin/categories", adminCreateCategoryRequest{Slug: "test-cat", Title: "تست"}},
		{http.MethodGet, "/api/admin/orders", nil},
		{http.MethodGet, "/api/admin/buy-requests", nil},
	}

	for _, route := range adminRoutes {
		// Unauthenticated -> 401
		ts.do(route.method, route.path, "", route.body).
			requireStatus(t, http.StatusUnauthorized)

		// Buyer -> 403
		res := ts.do(route.method, route.path, buyer.token, route.body).
			requireStatus(t, http.StatusForbidden)
		requireEqual(t, "buyer error", res.errorMessage(t), "admin access required")

		// Seller -> 403
		res = ts.do(route.method, route.path, seller.token, route.body).
			requireStatus(t, http.StatusForbidden)
		requireEqual(t, "seller error", res.errorMessage(t), "admin access required")
	}

	// Admin succeeds on dashboard.
	ts.do(http.MethodGet, "/api/admin/dashboard", admin.token, nil).
		requireStatus(t, http.StatusOK)
}

func TestAdminDashboardStats(t *testing.T) {
	ts := newTestServer(t)
	admin := ts.freshAdmin()
	_ = ts.freshBuyer()
	_ = ts.freshSeller()

	var stats db.AdminDashboardStats
	ts.do(http.MethodGet, "/api/admin/dashboard", admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &stats)

	// Seeded buyer + seeded seller + freshBuyer + freshSeller + freshAdmin = 5 users.
	requireEqual(t, "total_users", stats.TotalUsers, 5)
	requireEqual(t, "total_buyers", stats.TotalBuyers, 2)
	requireEqual(t, "total_sellers", stats.TotalSellers, 2)
	requireEqual(t, "total_admins", stats.TotalAdmins, 1)
	requireEqual(t, "pending_supplier_verifications", stats.PendingSupplierVerifications, 1)
	requireEqual(t, "total_products", stats.TotalProducts, 9)
	requireEqual(t, "total_orders", stats.TotalOrders, 5)
	requireEqual(t, "total_buy_requests", stats.TotalBuyRequests, 3)
}

func TestAdminSupplierVerificationLifecycle(t *testing.T) {
	ts := newTestServer(t)
	admin := ts.freshAdmin()
	seller := ts.freshSeller()

	// Seller creates and submits a complete registration dossier using the
	// existing wizard helpers.
	created := createDraft(t, ts, seller)

	ts.do(http.MethodPatch, fmt.Sprintf("/api/supplier-registrations/%d/step2", created.ID), seller.token, validStep2()).
		requireStatus(t, http.StatusOK)

	ts.do(http.MethodPatch, fmt.Sprintf("/api/supplier-registrations/%d/step3", created.ID), seller.token, validStep3()).
		requireStatus(t, http.StatusOK)

	ts.uploadBothDocuments(t, created.ID, seller.token)

	ts.do(http.MethodPost, fmt.Sprintf("/api/supplier-registrations/%d/submit", created.ID), seller.token, nil).
		requireStatus(t, http.StatusOK)

	// Admin lists submitted suppliers.
	var list struct {
		Items []db.Registration `json:"items"`
		Total int               `json:"total"`
	}
	ts.do(http.MethodGet, "/api/admin/suppliers?status=submitted", admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &list)
	if list.Total < 2 {
		t.Fatalf("expected at least 2 submitted suppliers, got %d", list.Total)
	}

	// Admin views detail.
	var detail db.RegistrationDetail
	ts.do(http.MethodGet, fmt.Sprintf("/api/admin/suppliers/%d", created.ID), admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &detail)
	requireEqual(t, "legal_name", detail.LegalName, "بازرگانی نمونه البرز")

	// Reject with reason.
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.token, adminSupplierStatusRequest{
		Status: db.RegistrationRejected,
		Reason: "مدارک ناخوانا است",
	}).requireStatus(t, http.StatusOK).decode(t, &detail)
	requireEqual(t, "rejected status", detail.Status, db.RegistrationRejected)
	requireEqual(t, "rejected reason", detail.StatusReason, "مدارک ناخوانا است")

	// Approve.
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.token, adminSupplierStatusRequest{
		Status: db.RegistrationApproved,
		Reason: "تأیید نهایی",
	}).requireStatus(t, http.StatusOK).decode(t, &detail)
	requireEqual(t, "approved status", detail.Status, db.RegistrationApproved)
	if detail.ReviewedBy == nil || *detail.ReviewedBy != admin.user.ID {
		t.Fatalf("expected reviewed_by=%d, got %v", admin.user.ID, detail.ReviewedBy)
	}

	// Suspend.
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.token, adminSupplierStatusRequest{
		Status: db.RegistrationSuspended,
		Reason: "نقض قوانین بازار",
	}).requireStatus(t, http.StatusOK).decode(t, &detail)
	requireEqual(t, "suspended status", detail.Status, db.RegistrationSuspended)

	// Invalid status -> 400.
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.token, adminSupplierStatusRequest{
		Status: "draft",
	}).requireStatus(t, http.StatusBadRequest)
}

func TestAdminUserManagementAndBanEnforcement(t *testing.T) {
	ts := newTestServer(t)
	admin := ts.freshAdmin()
	buyer := ts.freshBuyer()

	ts.do(http.MethodPost, "/api/auth/set-password", buyer.token, setPasswordRequest{
		NewPassword: "BuyerPass123",
	}).requireStatus(t, http.StatusOK)

	// Admin cannot deactivate their own account -> 400.
	res := ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/status", admin.user.ID), admin.token, map[string]any{
		"is_active": false,
	}).requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "self-ban error", res.errorMessage(t), "cannot deactivate your own admin account")

	// List users filtered by role and search query.
	var list struct {
		Items []userResponse `json:"items"`
		Total int            `json:"total"`
	}
	ts.do(http.MethodGet, fmt.Sprintf("/api/admin/users?role=%s&q=%s", auth.RoleBuyer, buyer.user.Phone), admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &list)
	requireEqual(t, "filtered user count", list.Total, 1)
	requireEqual(t, "filtered user id", list.Items[0].ID, buyer.user.ID)

	// Ban buyer.
	var updated userResponse
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/status", buyer.user.ID), admin.token, map[string]any{
		"is_active": false,
	}).requireStatus(t, http.StatusOK).decode(t, &updated)
	requireEqual(t, "is_active after ban", updated.IsActive, false)

	// Banned buyer's existing JWT is immediately rejected on protected endpoints.
	res = ts.do(http.MethodGet, "/api/auth/me", buyer.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "suspended jwt error", res.errorMessage(t), "account is suspended")

	// Banned buyer cannot log in with password.
	res = ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Phone:    buyer.user.Phone,
		Password: "BuyerPass123",
	}).requireStatus(t, http.StatusForbidden)
	requireEqual(t, "suspended login error", res.errorMessage(t), "account is suspended")

	// Unban buyer -> access and login work again.
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/status", buyer.user.ID), admin.token, map[string]any{
		"is_active": true,
	}).requireStatus(t, http.StatusOK).decode(t, &updated)
	requireEqual(t, "is_active after unban", updated.IsActive, true)

	ts.do(http.MethodGet, "/api/auth/me", buyer.token, nil).
		requireStatus(t, http.StatusOK)
}

func TestAdminProductModerationAndCategoryCRUD(t *testing.T) {
	ts := newTestServer(t)
	admin := ts.freshAdmin()

	// Hide product 1.
	var prod db.Product
	ts.do(http.MethodPatch, "/api/admin/products/1/status", admin.token, adminProductStatusRequest{
		Status: db.ProductStatusHidden,
	}).requireStatus(t, http.StatusOK).decode(t, &prod)
	requireEqual(t, "hidden product status", prod.Status, db.ProductStatusHidden)

	// Public product detail returns 404 when hidden, and public list has 8 items.
	ts.do(http.MethodGet, "/api/products/1", "", nil).
		requireStatus(t, http.StatusNotFound)

	var pubList struct {
		Total int `json:"total"`
	}
	ts.do(http.MethodGet, "/api/products", "", nil).
		requireStatus(t, http.StatusOK).
		decode(t, &pubList)
	requireEqual(t, "public visible products", pubList.Total, 8)

	// Admin list with status=hidden shows product 1.
	var adminProdList struct {
		Items []db.Product `json:"items"`
		Total int          `json:"total"`
	}
	ts.do(http.MethodGet, "/api/admin/products?status=hidden", admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &adminProdList)
	requireEqual(t, "hidden products count", adminProdList.Total, 1)
	requireEqual(t, "hidden product id", adminProdList.Items[0].ID, int64(1))

	// Re-approve product 1 -> public access returns 200 again.
	ts.do(http.MethodPatch, "/api/admin/products/1/status", admin.token, adminProductStatusRequest{
		Status: db.ProductStatusApproved,
	}).requireStatus(t, http.StatusOK)
	ts.do(http.MethodGet, "/api/products/1", "", nil).
		requireStatus(t, http.StatusOK)

	// Delete product 9.
	ts.do(http.MethodDelete, "/api/admin/products/9", admin.token, nil).
		requireStatus(t, http.StatusNoContent)
	ts.do(http.MethodGet, "/api/products/9", "", nil).
		requireStatus(t, http.StatusNotFound)

	// Category CRUD: Create -> Conflict on duplicate slug -> Update -> Delete.
	var cat db.Category
	ts.do(http.MethodPost, "/api/admin/categories", admin.token, adminCreateCategoryRequest{
		Slug:      "chemicals",
		Title:     "مواد شیمیایی",
		SortOrder: 10,
	}).requireStatus(t, http.StatusCreated).decode(t, &cat)
	requireEqual(t, "category slug", cat.Slug, "chemicals")

	ts.do(http.MethodPost, "/api/admin/categories", admin.token, adminCreateCategoryRequest{
		Slug:  "chemicals",
		Title: "تکراری",
	}).requireStatus(t, http.StatusConflict)

	newTitle := "محصولات شیمیایی صنعتی"
	ts.do(http.MethodPatch, fmt.Sprintf("/api/admin/categories/%d", cat.ID), admin.token, adminUpdateCategoryRequest{
		Title: &newTitle,
	}).requireStatus(t, http.StatusOK).decode(t, &cat)
	requireEqual(t, "updated category title", cat.Title, newTitle)

	ts.do(http.MethodDelete, fmt.Sprintf("/api/admin/categories/%d", cat.ID), admin.token, nil).
		requireStatus(t, http.StatusNoContent)
	ts.do(http.MethodDelete, fmt.Sprintf("/api/admin/categories/%d", cat.ID), admin.token, nil).
		requireStatus(t, http.StatusNotFound)
}

func TestAdminOrdersAndBuyRequestsOversight(t *testing.T) {
	ts := newTestServer(t)
	admin := ts.freshAdmin()

	var ordersResp struct {
		Items []db.Order `json:"items"`
		Total int        `json:"total"`
	}
	ts.do(http.MethodGet, "/api/admin/orders", admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &ordersResp)
	requireEqual(t, "total orders", ordersResp.Total, 5)

	ts.do(http.MethodGet, "/api/admin/orders?status=delivered", admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &ordersResp)
	if ordersResp.Total == 0 {
		t.Fatal("expected at least 1 delivered order")
	}

	var rfqResp struct {
		Items []db.BuyRequest `json:"items"`
		Total int             `json:"total"`
	}
	ts.do(http.MethodGet, "/api/admin/buy-requests?q=برنج", admin.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &rfqResp)
	requireEqual(t, "filtered buy requests", rfqResp.Total, 1)
}

func TestSeedAdminFromEnvAndPasswordLogin(t *testing.T) {
	ts := newTestServer(t)

	// 09120000000 is already seeded as the dev buyer; seedAdminFromEnv must
	// promote it to admin and set the configured password hash.
	t.Setenv("ADMIN_PHONE", "09120000000")
	t.Setenv("ADMIN_PASSWORD", "Admin12345")

	if err := seedAdminFromEnv(t.Context(), ts.server.store); err != nil {
		t.Fatalf("seedAdminFromEnv: %v", err)
	}

	for _, phoneInput := range []string{"09120000000", "9120000000"} {
		var resp authResponse
		ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
			Identifier: phoneInput,
			Password:   "Admin12345",
		}).requireStatus(t, http.StatusOK).decode(t, &resp)

		requireEqual(t, "role for "+phoneInput, resp.User.Role, auth.RoleAdmin)
		requireEqual(t, "phone for "+phoneInput, resp.User.Phone, "9120000000")

		ts.do(http.MethodGet, "/api/admin/dashboard", resp.Token, nil).
			requireStatus(t, http.StatusOK)
	}
}
