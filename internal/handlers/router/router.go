// Package router wires all HTTP API endpoints to their handler packages.
package router

import (
	"log"
	"net/http"

	"omderah-backend/internal/handlers/admin"
	"omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/common"
	"omderah-backend/internal/handlers/negotiations"
	"omderah-backend/internal/handlers/orders"
	"omderah-backend/internal/handlers/products"
	"omderah-backend/internal/handlers/seller"
	"omderah-backend/internal/handlers/suppliers"
)

// NewMux registers every endpoint of the API. The tests build the same mux, so
// the routing table they exercise is the one the command serves.
func NewMux(s *common.Server) *http.ServeMux {
	authH := auth.New(s)
	productsH := products.New(s)
	ordersH := orders.New(s)
	suppliersH := suppliers.New(s)
	negotiationsH := negotiations.New(s)
	adminH := admin.New(s)
	sellerH := seller.New(s)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("GET /api/categories", func(w http.ResponseWriter, r *http.Request) {
		handleCategories(w, r, s)
	})
	mux.HandleFunc("GET /api/products", productsH.HandleProducts)
	mux.HandleFunc("GET /api/products/facets", productsH.HandleProductFacets)
	mux.HandleFunc("GET /api/products/{id}", productsH.HandleProduct)
	mux.HandleFunc("GET /api/suppliers", suppliersH.HandleSuppliers)
	mux.HandleFunc("GET /api/suppliers/{id}", suppliersH.HandleSupplier)

	mux.HandleFunc("GET /api/buy-requests", ordersH.HandleBuyRequests)
	mux.Handle("POST /api/buyer/requests", s.AuthRequired(http.HandlerFunc(ordersH.HandleCreateBuyRequest)))
	mux.Handle("GET /api/buyer/requests", s.AuthRequired(http.HandlerFunc(ordersH.HandleMyBuyRequests)))
	mux.Handle("GET /api/buyer/requests/{id}", s.AuthRequired(http.HandlerFunc(ordersH.HandleMyBuyRequest)))
	mux.Handle("GET /api/buyer/orders", s.AuthRequired(http.HandlerFunc(ordersH.HandleMyOrders)))
	mux.Handle("GET /api/buyer/orders/{id}", s.AuthRequired(http.HandlerFunc(ordersH.HandleMyOrder)))

	mux.Handle("GET /api/buyer/saved-products", s.AuthRequired(http.HandlerFunc(productsH.HandleSavedProducts)))
	mux.Handle("POST /api/buyer/saved-products", s.AuthRequired(http.HandlerFunc(productsH.HandleSaveProduct)))
	mux.Handle("DELETE /api/buyer/saved-products/{product_id}", s.AuthRequired(http.HandlerFunc(productsH.HandleUnsaveProduct)))

	mux.Handle("POST /api/buyer/orders", s.AuthRequired(http.HandlerFunc(ordersH.HandleCreateBuyerOrder)))
	mux.Handle("GET /api/seller/orders", s.AuthRequired(http.HandlerFunc(ordersH.HandleSellerOrders)))
	mux.Handle("PATCH /api/seller/orders/{id}", s.AuthRequired(http.HandlerFunc(ordersH.HandleSellerOrderStatus)))

	mux.Handle("GET /api/buyer/negotiations", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleBuyerNegotiations)))
	mux.Handle("POST /api/buyer/negotiations", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleCreateBuyerNegotiation)))
	mux.Handle("GET /api/buyer/negotiations/{id}", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleBuyerNegotiation)))
	mux.Handle("GET /api/buyer/negotiations/{id}/invoice", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleBuyerNegotiationInvoice)))
	mux.Handle("POST /api/buyer/negotiations/{id}/messages", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleBuyerNegotiationMessage)))
	mux.Handle("POST /api/buyer/negotiations/{id}/proposals", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleBuyerNegotiationProposal)))
	mux.Handle("POST /api/buyer/negotiations/{id}/proposals/{proposalId}/accept", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleBuyerProposalAccept)))
	mux.Handle("GET /api/seller/negotiations", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleSellerNegotiations)))
	mux.Handle("GET /api/seller/negotiations/{id}", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleSellerNegotiation)))
	mux.Handle("POST /api/seller/negotiations/{id}/messages", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleSellerNegotiationMessage)))
	mux.Handle("POST /api/seller/negotiations/{id}/proposals", s.AuthRequired(http.HandlerFunc(negotiationsH.HandleSellerNegotiationProposal)))

	mux.Handle("GET /api/seller/dashboard", s.AuthRequired(http.HandlerFunc(sellerH.HandleSellerDashboard)))
	mux.Handle("GET /api/seller/products", s.AuthRequired(http.HandlerFunc(sellerH.HandleSellerProducts)))
	mux.Handle("POST /api/seller/products", s.AuthRequired(http.HandlerFunc(sellerH.HandleCreateSellerProduct)))
	mux.Handle("GET /api/seller/report", s.AuthRequired(http.HandlerFunc(sellerH.HandleSellerReport)))

	mux.HandleFunc("POST /api/auth/send-otp", authH.HandleSendOTP)
	mux.HandleFunc("POST /api/auth/verify-otp", authH.HandleVerifyOTP)
	mux.HandleFunc("POST /api/auth/login", authH.HandlePasswordLogin)
	mux.Handle("POST /api/auth/set-password", s.AuthRequired(http.HandlerFunc(authH.HandleSetPassword)))
	mux.HandleFunc("POST /api/auth/forgot-password", authH.HandleForgotPassword)
	mux.HandleFunc("POST /api/auth/reset-password", authH.HandleResetPassword)
	mux.Handle("POST /api/auth/send-email-verification", s.AuthRequired(http.HandlerFunc(authH.HandleSendEmailVerification)))
	mux.HandleFunc("POST /api/auth/verify-email", authH.HandleVerifyEmail)
	mux.Handle("GET /api/auth/me", s.AuthRequired(http.HandlerFunc(authH.HandleMe)))

	mux.Handle("POST /api/supplier-registrations", s.AuthRequired(http.HandlerFunc(authH.HandleCreateRegistration)))
	mux.Handle("GET /api/supplier-registrations/me", s.AuthRequired(http.HandlerFunc(authH.HandleMyRegistration)))
	mux.Handle("GET /api/supplier-registrations/{id}", s.AuthRequired(http.HandlerFunc(authH.HandleRegistration)))
	mux.Handle("PATCH /api/supplier-registrations/{id}/step1", s.AuthRequired(http.HandlerFunc(authH.HandleStep1)))
	mux.Handle("PATCH /api/supplier-registrations/{id}/step2", s.AuthRequired(http.HandlerFunc(authH.HandleStep2)))
	mux.Handle("PATCH /api/supplier-registrations/{id}/step3", s.AuthRequired(http.HandlerFunc(authH.HandleStep3)))
	mux.Handle("POST /api/supplier-registrations/{id}/documents", s.AuthRequired(http.HandlerFunc(authH.HandleUploadDocument)))
	mux.Handle("POST /api/supplier-registrations/{id}/submit", s.AuthRequired(http.HandlerFunc(authH.HandleSubmitRegistration)))

	mux.Handle("GET /api/admin/dashboard", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminDashboard)))
	mux.Handle("GET /api/admin/suppliers", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminSuppliers)))
	mux.Handle("GET /api/admin/suppliers/{id}", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminSupplier)))
	mux.Handle("PATCH /api/admin/suppliers/{id}/status", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminSupplierStatus)))
	mux.Handle("GET /api/admin/users", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminUsers)))
	mux.Handle("PATCH /api/admin/users/{id}/status", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminUserStatus)))
	mux.Handle("GET /api/admin/products", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminProducts)))
	mux.Handle("PATCH /api/admin/products/{id}/status", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminProductStatus)))
	mux.Handle("DELETE /api/admin/products/{id}", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminDeleteProduct)))
	mux.Handle("POST /api/admin/categories", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminCreateCategory)))
	mux.Handle("PATCH /api/admin/categories/{id}", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminUpdateCategory)))
	mux.Handle("DELETE /api/admin/categories/{id}", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminDeleteCategory)))
	mux.Handle("GET /api/admin/orders", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminOrders)))
	mux.Handle("GET /api/admin/buy-requests", s.AdminRequired(http.HandlerFunc(adminH.HandleAdminBuyRequests)))

	return mux
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	common.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func handleCategories(w http.ResponseWriter, r *http.Request, s *common.Server) {
	categories, err := s.Store.Categories(r.Context())
	if err != nil {
		log.Printf("list categories: %v", err)
		common.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load categories"})
		return
	}

	common.WriteJSON(w, http.StatusOK, categories)
}
