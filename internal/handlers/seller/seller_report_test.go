package seller_test

import (
	"encoding/csv"
	"net/http"
	"omderah-backend/internal/handlers/testutil"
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
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	answer := ts.Do(http.MethodGet, "/api/seller/report?format=csv", seller.Token, nil).
		RequireStatus(t, http.StatusOK)

	testutil.RequireEqual(t, "content type", answer.Header.Get("Content-Type"), "text/csv; charset=utf-8")
	testutil.RequireEqual(t, "disposition", answer.Header.Get("Content-Disposition"),
		`attachment; filename="report.csv"`)

	rows := decodeReport(t, answer.Body)
	testutil.RequireEqual(t, "rows", len(rows), 2)

	header := strings.Join(rows[0], ",")
	testutil.RequireEqual(t, "header", header,
		"order_number,date,product,quantity,unit_price,total_price,status")

	// The seeded seller owns order 1405-0842: rice, 1000 kg, 130,000 tomans a
	// kilo, dated 12 Mehr 1405 (2026-10-04 UTC).
	row := rows[1]
	testutil.RequireEqual(t, "order number", row[0], "1405-0842")
	testutil.RequireEqual(t, "date", row[1], "2026-10-04")
	testutil.RequireEqual(t, "product", row[2], "برنج طارم هاشمی درجه یک")
	testutil.RequireEqual(t, "quantity", row[3], "۱,۰۰۰ کیلوگرم")
	testutil.RequireEqual(t, "unit price", row[4], "130000")
	testutil.RequireEqual(t, "total price", row[5], "130000000")
	testutil.RequireEqual(t, "status", row[6], "producing")

	// The report is scoped to the caller: a seller without an order still
	// downloads the header row only.
	other := ts.FreshSeller()
	rows = decodeReport(t, ts.Do(http.MethodGet, "/api/seller/report?format=csv", other.Token, nil).
		RequireStatus(t, http.StatusOK).Body)
	testutil.RequireEqual(t, "fresh seller rows", len(rows), 1)
}

// TestSellerReportGuards covers the format switch and the access rules.
func TestSellerReportGuards(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.SeedSellerSession()

	for _, format := range []string{"", "?format=", "?format=pdf", "?format=xlsx"} {
		res := ts.Do(http.MethodGet, "/api/seller/report"+format, seller.Token, nil).
			RequireStatus(t, http.StatusBadRequest)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), `format must be "csv"`)
	}

	res := ts.Do(http.MethodGet, "/api/seller/report?format=csv", "", nil).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	buyer := ts.FreshBuyer()
	res = ts.Do(http.MethodGet, "/api/seller/report?format=csv", buyer.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts can use the seller area")
}
