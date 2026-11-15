package main

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"omderah-backend/internal/db"
)

// sellerProductUnit is the unit of a product published through the API: the
// modal asks for a base price per kilo ("قیمت پایه هر کیلو (تومان)") and the
// catalogue rows are labelled the same way.
const sellerProductUnit = "تومان / کیلوگرم"

// sellerDashboardResponse is the body of GET /api/seller/dashboard: the three
// seeded showcase blocks of the page plus the numbers computed from the
// database.
type sellerDashboardResponse struct {
	Stats            []db.SellerStat       `json:"stats"`
	Chart            []db.SellerChartPoint `json:"chart"`
	Funnel           []db.SellerFunnelStep `json:"funnel"`
	OpenNegotiations int                   `json:"open_negotiations"`
	TotalProducts    int                   `json:"total_products"`
	TotalOrders      int                   `json:"total_orders"`
}

// sellerProductPayload is the body of POST /api/seller/products: the three
// inputs of the "افزودن کالای عمده جدید" modal (name, min order in kg, base
// price per kg) plus the optional display fields the catalogue rows carry.
type sellerProductPayload struct {
	Title         string `json:"title"`
	MinOrderValue int64  `json:"min_order_value"`
	PriceFrom     int64  `json:"price_from"`
	Unit          string `json:"unit"`
	// Category is accepted for forward compatibility, like the category
	// filter of GET /api/products: the products table has no category column
	// and neither seed array tags its rows, so it is not stored.
	Category string `json:"category"`
	Badge    string `json:"badge"`
	ImageURL string `json:"image_url"`
}

// handleSellerDashboard answers the seller dashboard
// (app/(dashboard)/seller/dashboard/page.tsx): the four KPI cards, the five
// chart points and the three funnel steps exactly as seeded from that page,
// plus the live counts of the caller.
func (s *server) handleSellerDashboard(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerArea(w, r)
	if !ok {
		return
	}

	stats, err := s.store.SellerStats(r.Context())
	if err != nil {
		log.Printf("seller dashboard: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load the dashboard")
		return
	}

	chart, err := s.store.SellerChartPoints(r.Context())
	if err != nil {
		log.Printf("seller dashboard chart: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load the dashboard")
		return
	}

	funnel, err := s.store.SellerFunnel(r.Context())
	if err != nil {
		log.Printf("seller dashboard funnel: %v", err)
		writeError(w, http.StatusInternalServerError, "could not load the dashboard")
		return
	}

	counts, err := s.store.SellerCounts(r.Context(), claims.UserID)
	if err != nil {
		log.Printf("seller dashboard counts of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the dashboard")
		return
	}

	writeJSON(w, http.StatusOK, sellerDashboardResponse{
		Stats:            stats,
		Chart:            chart,
		Funnel:           funnel,
		OpenNegotiations: counts.OpenNegotiations,
		TotalProducts:    counts.TotalProducts,
		TotalOrders:      counts.TotalOrders,
	})
}

// handleSellerProducts lists the products the caller published, paged.
func (s *server) handleSellerProducts(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerArea(w, r)
	if !ok {
		return
	}

	page, perPage := pagination(r)

	products, total, err := s.store.SellerProducts(r.Context(), claims.UserID, perPage, (page-1)*perPage)
	if err != nil {
		log.Printf("list products of seller %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the products")
		return
	}

	writeList(w, products, total, page, perPage)
}

// handleCreateSellerProduct publishes one product for the caller. The supplier
// block comes from the caller's supplier registration, so a seller without a
// dossier is rejected with 422 instead of publishing an unattributed row.
func (s *server) handleCreateSellerProduct(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerArea(w, r)
	if !ok {
		return
	}

	var payload sellerProductPayload
	if !decodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := collect(payload.issues()); len(fields) > 0 {
		writeValidation(w, fields)
		return
	}

	registration, err := s.store.RegistrationByUser(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusUnprocessableEntity, "complete your supplier registration first")
		return
	}
	if err != nil {
		log.Printf("create product: load registration of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the registration")
		return
	}

	product, err := s.store.CreateProduct(r.Context(), db.NewProduct{
		Title:            payload.Title,
		SupplierName:     registration.LegalName,
		SupplierLocation: supplierLocation(registration.Registration),
		Province:         registration.Province,
		MinOrderValue:    payload.MinOrderValue,
		MinOrderLabel:    persianNumber(payload.MinOrderValue) + " کیلوگرم",
		PriceFrom:        payload.PriceFrom,
		Unit:             payload.Unit,
		Badge:            payload.Badge,
		ImageURL:         payload.ImageURL,
		CreatedBy:        claims.UserID,
	})
	if err != nil {
		log.Printf("create product of seller %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not create the product")
		return
	}

	writeJSON(w, http.StatusCreated, product)
}

// supplierLocation joins the province and the city of a dossier the way the
// catalogue labels its rows ("مازندران · بابل"). A dossier that stopped before
// the address step answers with whatever it has, possibly "".
func supplierLocation(registration db.Registration) string {
	parts := make([]string, 0, 2)
	if registration.Province != "" {
		parts = append(parts, registration.Province)
	}
	if registration.City != "" {
		parts = append(parts, registration.City)
	}

	return strings.Join(parts, " · ")
}

// persianNumber renders an integer the way the frontend writes quantities:
// Persian digits with groups of three separated by commas ("۱,۰۰۰"), like the
// min_order_label of the seeded rows ("۵۰۰ کیلوگرم", "۱ تن").
func persianNumber(value int64) string {
	ascii := strconv.FormatInt(value, 10)

	var builder strings.Builder
	builder.Grow(len(ascii) + len(ascii)/3)

	for index, digit := range ascii {
		if index > 0 && (len(ascii)-index)%3 == 0 && digit >= '0' && digit <= '9' {
			builder.WriteRune(',')
		}
		if digit >= '0' && digit <= '9' {
			builder.WriteRune('۰' + (digit - '0'))
			continue
		}
		builder.WriteRune(digit)
	}

	return builder.String()
}

// normalize trims the text fields and fills the default unit before
// validation.
func (p *sellerProductPayload) normalize() {
	p.Title = strings.TrimSpace(p.Title)
	p.Unit = strings.TrimSpace(p.Unit)
	p.Category = strings.TrimSpace(p.Category)
	p.Badge = strings.TrimSpace(p.Badge)
	p.ImageURL = strings.TrimSpace(p.ImageURL)

	if p.Unit == "" {
		p.Unit = sellerProductUnit
	}
}

// issues reports the first problem of every field of the modal, in form order.
func (p sellerProductPayload) issues() []fieldIssue {
	return []fieldIssue{
		{"title", requireNotEmpty(p.Title)},
		{"min_order_value", requirePositiveAmount(p.MinOrderValue)},
		{"price_from", requirePositiveAmount(p.PriceFrom)},
	}
}
