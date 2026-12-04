package seller

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"net/http"
	"omderah-backend/internal/handlers/common"
	"strconv"
	"strings"
	"time"

	"omderah-backend/internal/db"
)

// reportFileName is the file name of the seller report download: the form the
// "دریافت گزارش" button of the dashboard saves it under.
const reportFileName = "report.csv"

// sellerReportHeader is the first row of the report: the columns the dashboard
// table shows plus the two money columns of an order.
var sellerReportHeader = []string{
	"order_number", "date", "product", "quantity", "unit_price", "total_price", "status",
}

// handleSellerReport downloads the orders of the caller's legal entity as a CSV
// attachment. Only format=csv is served: the dashboard button always asks for
// that one, so any other value is a client bug and answers 400.
func (h *Handler) HandleSellerReport(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.SellerArea(w, r)
	if !ok {
		return
	}

	if format := strings.TrimSpace(r.URL.Query().Get("format")); format != "csv" {
		common.WriteError(w, http.StatusBadRequest, `format must be "csv"`)
		return
	}

	// The orders of a seller are the rows carrying the legal name of its
	// supplier dossier; an account without a dossier exports an empty report,
	// like GET /api/seller/orders answers an empty page for it.
	supplierName := ""
	registration, err := h.Store.RegistrationByUser(r.Context(), claims.UserID)
	switch {
	case err == nil:
		supplierName = registration.LegalName
	case !errors.Is(err, db.ErrNotFound):
		log.Printf("seller report: load registration of user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the report")
		return
	}

	orders, err := h.Store.SupplierOrders(r.Context(), supplierName)
	if err != nil {
		log.Printf("seller report of user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not load the report")
		return
	}

	payload, err := sellerReportCSV(orders)
	if err != nil {
		log.Printf("seller report of user %d: %v", claims.UserID, err)
		common.WriteError(w, http.StatusInternalServerError, "could not build the report")
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="`+reportFileName+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)

	if _, err := w.Write(payload); err != nil {
		log.Printf("seller report of user %d: write body: %v", claims.UserID, err)
	}
}

// sellerReportCSV renders the rows of the report. The date column is the
// calendar day of created_at in UTC ("2026-10-04"); the two prices stay plain
// integers, so a spreadsheet can sum them.
func sellerReportCSV(orders []db.Order) ([]byte, error) {
	var buffer bytes.Buffer

	writer := csv.NewWriter(&buffer)
	if err := writer.Write(sellerReportHeader); err != nil {
		return nil, fmt.Errorf("write report header: %w", err)
	}

	for _, order := range orders {
		record := []string{
			order.OrderNumber,
			time.Unix(order.CreatedAt, 0).UTC().Format(time.DateOnly),
			order.ProductTitle,
			order.QuantityLabel,
			strconv.FormatInt(order.UnitPrice, 10),
			strconv.FormatInt(order.TotalPrice, 10),
			order.Status,
		}
		if err := writer.Write(record); err != nil {
			return nil, fmt.Errorf("write report row %s: %w", order.OrderNumber, err)
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, fmt.Errorf("flush report: %w", err)
	}

	return buffer.Bytes(), nil
}
