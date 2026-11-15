package main

import (
	"encoding/csv"
	"net/http"
	"strings"
	"testing"
)

// decodeReport parses the body of a seller report answer.
func decodeReport(t *testing.T, body []byte) [][]string {
	t.Helper()

	rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	if err != nil {
		t.Fatalf("parse report csv: %v (body: %s)", err, body)
	}

	return rows
}

// TestSellerReportCSV covers the download of the dashboard's "دریافت گزارش"
// control: a CSV attachment holding the orders of the caller's legal entity.
func TestSellerReportCSV(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	answer := ts.do(http.MethodGet, "/api/seller/report?format=csv", seller.token, nil).
		requireStatus(t, http.StatusOK)

	requireEqual(t, "content type", answer.header.Get("Content-Type"), "text/csv; charset=utf-8")
	requireEqual(t, "disposition", answer.header.Get("Content-Disposition"),
		`attachment; filename="report.csv"`)

	rows := decodeReport(t, answer.body)
	requireEqual(t, "rows", len(rows), 2)

	header := strings.Join(rows[0], ",")
	requireEqual(t, "header", header,
		"order_number,date,product,quantity,unit_price,total_price,status")

	// The seeded seller owns order 1405-0842: rice, 1000 kg, 130,000 tomans a
	// kilo, dated 12 Mehr 1405 (2026-10-04 UTC).
	row := rows[1]
	requireEqual(t, "order number", row[0], "1405-0842")
	requireEqual(t, "date", row[1], "2026-10-04")
	requireEqual(t, "product", row[2], "برنج طارم هاشمی درجه یک")
	requireEqual(t, "quantity", row[3], "۱,۰۰۰ کیلوگرم")
	requireEqual(t, "unit price", row[4], "130000")
	requireEqual(t, "total price", row[5], "130000000")
	requireEqual(t, "status", row[6], "producing")

	// The report is scoped to the caller: a seller without an order still
	// downloads the header row only.
	other := ts.freshSeller()
	rows = decodeReport(t, ts.do(http.MethodGet, "/api/seller/report?format=csv", other.token, nil).
		requireStatus(t, http.StatusOK).body)
	requireEqual(t, "fresh seller rows", len(rows), 1)
}

// TestSellerReportGuards covers the format switch and the access rules.
func TestSellerReportGuards(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.seedSellerSession()

	for _, format := range []string{"", "?format=", "?format=pdf", "?format=xlsx"} {
		res := ts.do(http.MethodGet, "/api/seller/report"+format, seller.token, nil).
			requireStatus(t, http.StatusBadRequest)
		requireEqual(t, "error", res.errorMessage(t), `format must be "csv"`)
	}

	res := ts.do(http.MethodGet, "/api/seller/report?format=csv", "", nil).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	buyer := ts.freshBuyer()
	res = ts.do(http.MethodGet, "/api/seller/report?format=csv", buyer.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only seller accounts can use the seller area")
}
