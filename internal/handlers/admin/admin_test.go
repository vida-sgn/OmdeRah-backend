package admin_test

import (
	"fmt"
	"net/http"
	adminhandler "omderah-backend/internal/handlers/admin"
	authhandler "omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/common"
	"omderah-backend/internal/handlers/testutil"
	"testing"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

func TestAdminRBACEnforcement(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()
	seller := ts.FreshSeller()
	admin := ts.FreshAdmin()

	adminRoutes := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/admin/dashboard", nil},
		{http.MethodGet, "/api/admin/suppliers", nil},
		{http.MethodGet, "/api/admin/suppliers/1", nil},
		{http.MethodPatch, "/api/admin/suppliers/1/status", adminhandler.AdminSupplierStatusRequest{Status: "approved"}},
		{http.MethodGet, "/api/admin/users", nil},
		{http.MethodPatch, "/api/admin/users/1/status", map[string]any{"is_active": true}},
		{http.MethodGet, "/api/admin/products", nil},
		{http.MethodPatch, "/api/admin/products/1/status", adminhandler.AdminProductStatusRequest{Status: "approved"}},
		{http.MethodPost, "/api/admin/categories", adminhandler.AdminCreateCategoryRequest{Slug: "test-cat", Title: "تست"}},
		{http.MethodGet, "/api/admin/orders", nil},
		{http.MethodGet, "/api/admin/buy-requests", nil},
	}

	for _, route := range adminRoutes {
		// Unauthenticated -> 401
		ts.Do(route.method, route.path, "", route.body).
			RequireStatus(t, http.StatusUnauthorized)

		// Buyer -> 403
		res := ts.Do(route.method, route.path, buyer.Token, route.body).
			RequireStatus(t, http.StatusForbidden)
		testutil.RequireEqual(t, "buyer error", res.ErrorMessage(t), "admin access required")

		// Seller -> 403
		res = ts.Do(route.method, route.path, seller.Token, route.body).
			RequireStatus(t, http.StatusForbidden)
		testutil.RequireEqual(t, "seller error", res.ErrorMessage(t), "admin access required")
	}

	// Admin succeeds on dashboard.
	ts.Do(http.MethodGet, "/api/admin/dashboard", admin.Token, nil).
		RequireStatus(t, http.StatusOK)
}

func TestAdminDashboardStats(t *testing.T) {
	ts := testutil.NewTestServer(t)
	admin := ts.FreshAdmin()
	_ = ts.FreshBuyer()
	_ = ts.FreshSeller()

	var stats db.AdminDashboardStats
	ts.Do(http.MethodGet, "/api/admin/dashboard", admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &stats)

	// Seeded buyer + seeded seller + freshBuyer + freshSeller + freshAdmin = 5 users.
	testutil.RequireEqual(t, "total_users", stats.TotalUsers, 5)
	testutil.RequireEqual(t, "total_buyers", stats.TotalBuyers, 2)
	testutil.RequireEqual(t, "total_sellers", stats.TotalSellers, 2)
	testutil.RequireEqual(t, "total_admins", stats.TotalAdmins, 1)
	testutil.RequireEqual(t, "pending_supplier_verifications", stats.PendingSupplierVerifications, 1)
	testutil.RequireEqual(t, "total_products", stats.TotalProducts, 9)
	testutil.RequireEqual(t, "total_orders", stats.TotalOrders, 5)
	testutil.RequireEqual(t, "total_buy_requests", stats.TotalBuyRequests, 3)
}

func TestAdminSupplierVerificationLifecycle(t *testing.T) {
	ts := testutil.NewTestServer(t)
	admin := ts.FreshAdmin()
	seller := ts.FreshSeller()

	// Seller creates and submits a complete registration dossier using the
	// existing wizard helpers.
	created := createDraftHelper(t, ts, seller)

	ts.Do(http.MethodPatch, fmt.Sprintf("/api/supplier-registrations/%d/step2", created.ID), seller.Token, validStep2Helper()).
		RequireStatus(t, http.StatusOK)

	ts.Do(http.MethodPatch, fmt.Sprintf("/api/supplier-registrations/%d/step3", created.ID), seller.Token, validStep3Helper()).
		RequireStatus(t, http.StatusOK)

	ts.UploadBothDocuments(t, created.ID, seller.Token)

	ts.Do(http.MethodPost, fmt.Sprintf("/api/supplier-registrations/%d/submit", created.ID), seller.Token, nil).
		RequireStatus(t, http.StatusOK)

	// Admin lists submitted suppliers.
	var list struct {
		Items []db.Registration `json:"items"`
		Total int               `json:"total"`
	}
	ts.Do(http.MethodGet, "/api/admin/suppliers?status=submitted", admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &list)
	if list.Total < 2 {
		t.Fatalf("expected at least 2 submitted suppliers, got %d", list.Total)
	}

	// Admin views detail.
	var detail db.RegistrationDetail
	ts.Do(http.MethodGet, fmt.Sprintf("/api/admin/suppliers/%d", created.ID), admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &detail)
	testutil.RequireEqual(t, "legal_name", detail.LegalName, "بازرگانی نمونه البرز")

	// Reject with reason.
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.Token, adminhandler.AdminSupplierStatusRequest{
		Status: db.RegistrationRejected,
		Reason: "مدارک ناخوانا است",
	}).RequireStatus(t, http.StatusOK).Decode(t, &detail)
	testutil.RequireEqual(t, "rejected status", detail.Status, db.RegistrationRejected)
	testutil.RequireEqual(t, "rejected reason", detail.StatusReason, "مدارک ناخوانا است")

	// Approve.
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.Token, adminhandler.AdminSupplierStatusRequest{
		Status: db.RegistrationApproved,
		Reason: "تأیید نهایی",
	}).RequireStatus(t, http.StatusOK).Decode(t, &detail)
	testutil.RequireEqual(t, "approved status", detail.Status, db.RegistrationApproved)
	if detail.ReviewedBy == nil || *detail.ReviewedBy != admin.User.ID {
		t.Fatalf("expected reviewed_by=%d, got %v", admin.User.ID, detail.ReviewedBy)
	}

	// Suspend.
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.Token, adminhandler.AdminSupplierStatusRequest{
		Status: db.RegistrationSuspended,
		Reason: "نقض قوانین بازار",
	}).RequireStatus(t, http.StatusOK).Decode(t, &detail)
	testutil.RequireEqual(t, "suspended status", detail.Status, db.RegistrationSuspended)

	// Invalid status -> 400.
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/suppliers/%d/status", created.ID), admin.Token, adminhandler.AdminSupplierStatusRequest{
		Status: "draft",
	}).RequireStatus(t, http.StatusBadRequest)
}

func TestAdminUserManagementAndBanEnforcement(t *testing.T) {
	ts := testutil.NewTestServer(t)
	admin := ts.FreshAdmin()
	buyer := ts.FreshBuyer()

	ts.Do(http.MethodPost, "/api/auth/set-password", buyer.Token, authhandler.SetPasswordRequest{
		NewPassword: "BuyerPass123",
	}).RequireStatus(t, http.StatusOK)

	// Admin cannot deactivate their own account -> 400.
	res := ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/status", admin.User.ID), admin.Token, map[string]any{
		"is_active": false,
	}).RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "self-ban error", res.ErrorMessage(t), "cannot deactivate your own admin account")

	// List users filtered by role and search query.
	var list struct {
		Items []authhandler.UserResponse `json:"items"`
		Total int                        `json:"total"`
	}
	ts.Do(http.MethodGet, fmt.Sprintf("/api/admin/users?role=%s&q=%s", auth.RoleBuyer, buyer.User.Phone), admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &list)
	testutil.RequireEqual(t, "filtered user count", list.Total, 1)
	testutil.RequireEqual(t, "filtered user id", list.Items[0].ID, buyer.User.ID)

	// Ban buyer.
	var updated authhandler.UserResponse
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/status", buyer.User.ID), admin.Token, map[string]any{
		"is_active": false,
	}).RequireStatus(t, http.StatusOK).Decode(t, &updated)
	testutil.RequireEqual(t, "is_active after ban", updated.IsActive, false)

	// Banned buyer's existing JWT is immediately rejected on protected endpoints.
	res = ts.Do(http.MethodGet, "/api/auth/me", buyer.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "suspended jwt error", res.ErrorMessage(t), "account is suspended")

	// Banned buyer cannot log in with password.
	res = ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Phone:    buyer.User.Phone,
		Password: "BuyerPass123",
	}).RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "suspended login error", res.ErrorMessage(t), "account is suspended")

	// Unban buyer -> access and login work again.
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/status", buyer.User.ID), admin.Token, map[string]any{
		"is_active": true,
	}).RequireStatus(t, http.StatusOK).Decode(t, &updated)
	testutil.RequireEqual(t, "is_active after unban", updated.IsActive, true)

	ts.Do(http.MethodGet, "/api/auth/me", buyer.Token, nil).
		RequireStatus(t, http.StatusOK)
}

func TestAdminProductModerationAndCategoryCRUD(t *testing.T) {
	ts := testutil.NewTestServer(t)
	admin := ts.FreshAdmin()

	// Hide product 1.
	var prod db.Product
	ts.Do(http.MethodPatch, "/api/admin/products/1/status", admin.Token, adminhandler.AdminProductStatusRequest{
		Status: db.ProductStatusHidden,
	}).RequireStatus(t, http.StatusOK).Decode(t, &prod)
	testutil.RequireEqual(t, "hidden product status", prod.Status, db.ProductStatusHidden)

	// Public product detail returns 404 when hidden, and public list has 8 items.
	ts.Do(http.MethodGet, "/api/products/1", "", nil).
		RequireStatus(t, http.StatusNotFound)

	var pubList struct {
		Total int `json:"total"`
	}
	ts.Do(http.MethodGet, "/api/products", "", nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &pubList)
	testutil.RequireEqual(t, "public visible products", pubList.Total, 8)

	// Admin list with status=hidden shows product 1.
	var adminProdList struct {
		Items []db.Product `json:"items"`
		Total int          `json:"total"`
	}
	ts.Do(http.MethodGet, "/api/admin/products?status=hidden", admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &adminProdList)
	testutil.RequireEqual(t, "hidden products count", adminProdList.Total, 1)
	testutil.RequireEqual(t, "hidden product id", adminProdList.Items[0].ID, int64(1))

	// Re-approve product 1 -> public access returns 200 again.
	ts.Do(http.MethodPatch, "/api/admin/products/1/status", admin.Token, adminhandler.AdminProductStatusRequest{
		Status: db.ProductStatusApproved,
	}).RequireStatus(t, http.StatusOK)
	ts.Do(http.MethodGet, "/api/products/1", "", nil).
		RequireStatus(t, http.StatusOK)

	// Delete product 9.
	ts.Do(http.MethodDelete, "/api/admin/products/9", admin.Token, nil).
		RequireStatus(t, http.StatusNoContent)
	ts.Do(http.MethodGet, "/api/products/9", "", nil).
		RequireStatus(t, http.StatusNotFound)

	// Category CRUD: Create -> Conflict on duplicate slug -> Update -> Delete.
	var cat db.Category
	ts.Do(http.MethodPost, "/api/admin/categories", admin.Token, adminhandler.AdminCreateCategoryRequest{
		Slug:      "chemicals",
		Title:     "مواد شیمیایی",
		SortOrder: 10,
	}).RequireStatus(t, http.StatusCreated).Decode(t, &cat)
	testutil.RequireEqual(t, "category slug", cat.Slug, "chemicals")

	ts.Do(http.MethodPost, "/api/admin/categories", admin.Token, adminhandler.AdminCreateCategoryRequest{
		Slug:  "chemicals",
		Title: "تکراری",
	}).RequireStatus(t, http.StatusConflict)

	newTitle := "محصولات شیمیایی صنعتی"
	ts.Do(http.MethodPatch, fmt.Sprintf("/api/admin/categories/%d", cat.ID), admin.Token, adminhandler.AdminUpdateCategoryRequest{
		Title: &newTitle,
	}).RequireStatus(t, http.StatusOK).Decode(t, &cat)
	testutil.RequireEqual(t, "updated category title", cat.Title, newTitle)

	ts.Do(http.MethodDelete, fmt.Sprintf("/api/admin/categories/%d", cat.ID), admin.Token, nil).
		RequireStatus(t, http.StatusNoContent)
	ts.Do(http.MethodDelete, fmt.Sprintf("/api/admin/categories/%d", cat.ID), admin.Token, nil).
		RequireStatus(t, http.StatusNotFound)
}

func TestAdminOrdersAndBuyRequestsOversight(t *testing.T) {
	ts := testutil.NewTestServer(t)
	admin := ts.FreshAdmin()

	var ordersResp struct {
		Items []db.Order `json:"items"`
		Total int        `json:"total"`
	}
	ts.Do(http.MethodGet, "/api/admin/orders", admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &ordersResp)
	testutil.RequireEqual(t, "total orders", ordersResp.Total, 5)

	ts.Do(http.MethodGet, "/api/admin/orders?status=delivered", admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &ordersResp)
	if ordersResp.Total == 0 {
		t.Fatal("expected at least 1 delivered order")
	}

	var rfqResp struct {
		Items []db.BuyRequest `json:"items"`
		Total int             `json:"total"`
	}
	ts.Do(http.MethodGet, "/api/admin/buy-requests?q=برنج", admin.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &rfqResp)
	testutil.RequireEqual(t, "filtered buy requests", rfqResp.Total, 1)
}

func TestSeedAdminFromEnvAndPasswordLogin(t *testing.T) {
	ts := testutil.NewTestServer(t)

	// 09120000000 is already seeded as the dev buyer; seedAdminFromEnv must
	// promote it to admin and set the configured password hash.
	t.Setenv("ADMIN_PHONE", "09120000000")
	t.Setenv("ADMIN_PASSWORD", "Admin12345")

	if err := common.SeedAdminFromEnv(t.Context(), ts.Server.Store); err != nil {
		t.Fatalf("seedAdminFromEnv: %v", err)
	}

	for _, phoneInput := range []string{"09120000000", "9120000000"} {
		var resp authhandler.AuthResponse
		ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
			Identifier: phoneInput,
			Password:   "Admin12345",
		}).RequireStatus(t, http.StatusOK).Decode(t, &resp)

		testutil.RequireEqual(t, "role for "+phoneInput, resp.User.Role, auth.RoleAdmin)
		testutil.RequireEqual(t, "phone for "+phoneInput, resp.User.Phone, "9120000000")

		ts.Do(http.MethodGet, "/api/admin/dashboard", resp.Token, nil).
			RequireStatus(t, http.StatusOK)
	}
}

func createDraftHelper(t *testing.T, ts *testutil.TestServer, seller testutil.TestSession) db.RegistrationDetail {
	t.Helper()
	var reg db.RegistrationDetail
	ts.Do(http.MethodPost, "/api/supplier-registrations", seller.Token, map[string]any{
		"legal_name": "بازرگانی نمونه البرز", "business_type": "تولیدی", "activity_field": "خشکبار",
		"national_id": "10100000001", "economic_code": "123456789012", "chamber_reg_no": "12345",
		"landline": "02112345678", "province": "تهران", "city": "تهران", "address": "خیابان ولیعصر",
		"representative_name": "علی رضایی", "representative_mobile": "09120000001", "representative_role": "مدیرعامل",
	}).RequireStatus(t, http.StatusCreated).Decode(t, &reg)
	return reg
}
func validStep2Helper() map[string]any {
	return map[string]any{
		"company_name": "شرکت نمونه", "brand_name": "برند نمونه", "establishment_year": 1395,
		"postal_code": "1234567890", "description": "توضیحات نمونه",
		"owner_name": "علی رضایی", "owner_national_code": "0012345678",
	}
}
func validStep3Helper() map[string]any {
	return map[string]any{
		"warehouse_name": "انبار مرکزی", "province": "تهران", "city": "تهران",
		"postal_code": "1234567890", "address": "خیابان ولیعصر پلاک ۱۲۳",
		"warehouse_lat": 35.6892, "warehouse_lng": 51.3890,
	}
}
