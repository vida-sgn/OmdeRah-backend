package main

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"omderah-backend/internal/db"
)

// TestSupplierList covers the paged supplier list of the home page.
func TestSupplierList(t *testing.T) {
	ts := newTestServer(t)

	envelope := decodeList[db.Supplier](t, ts.do(http.MethodGet, "/api/suppliers", "", nil).
		requireStatus(t, http.StatusOK))

	requireEqual(t, "total", envelope.Total, 3)
	requireEqual(t, "items", len(envelope.Items), 3)
	requireEqual(t, "first name", envelope.Items[0].Name, "خشکبار سبز کرمان")
	requireEqual(t, "last name", envelope.Items[2].Name, "پترو پلیمر پارس")
	requireEqual(t, "first rating", envelope.Items[0].Rating, 4.8)
}

// TestSupplierDetailIncludesProducts covers the by-name product link of the
// supplier page.
func TestSupplierDetailIncludesProducts(t *testing.T) {
	ts := newTestServer(t)

	cases := []struct {
		id       int64
		name     string
		products []int64
	}{
		{1, "خشکبار سبز کرمان", []int64{7}},
		{2, "تجارت دیجیتال آریا", []int64{8}},
		{3, "پترو پلیمر پارس", []int64{9}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var detail db.SupplierDetail
			ts.do(http.MethodGet, fmt.Sprintf("/api/suppliers/%d", testCase.id), "", nil).
				requireStatus(t, http.StatusOK).
				decode(t, &detail)

			requireEqual(t, "id", detail.ID, testCase.id)
			requireEqual(t, "name", detail.Name, testCase.name)

			if got := productIDs(detail.Products); !slices.Equal(got, testCase.products) {
				t.Fatalf("product ids = %v, want %v", got, testCase.products)
			}
		})
	}
}

// TestSupplierNotFound covers the two rejections of the detail route.
func TestSupplierNotFound(t *testing.T) {
	ts := newTestServer(t)

	res := ts.do(http.MethodGet, "/api/suppliers/999", "", nil).requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "supplier not found")

	res = ts.do(http.MethodGet, "/api/suppliers/abc", "", nil).requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid supplier id")
}
