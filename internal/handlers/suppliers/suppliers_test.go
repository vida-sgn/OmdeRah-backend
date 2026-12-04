package suppliers_test

import (
	"fmt"
	"net/http"
	"omderah-backend/internal/handlers/testutil"
	"slices"
	"testing"

	"omderah-backend/internal/db"
)

// TestSupplierList covers the paged supplier list of the home page.
func TestSupplierList(t *testing.T) {
	ts := testutil.NewTestServer(t)

	envelope := testutil.DecodeList[db.Supplier](t, ts.Do(http.MethodGet, "/api/suppliers", "", nil).
		RequireStatus(t, http.StatusOK))

	testutil.RequireEqual(t, "total", envelope.Total, 3)
	testutil.RequireEqual(t, "items", len(envelope.Items), 3)
	testutil.RequireEqual(t, "first name", envelope.Items[0].Name, "خشکبار سبز کرمان")
	testutil.RequireEqual(t, "last name", envelope.Items[2].Name, "پترو پلیمر پارس")
	testutil.RequireEqual(t, "first rating", envelope.Items[0].Rating, 4.8)
}

// TestSupplierDetailIncludesProducts covers the by-name product link of the
// supplier page.
func TestSupplierDetailIncludesProducts(t *testing.T) {
	ts := testutil.NewTestServer(t)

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
			ts.Do(http.MethodGet, fmt.Sprintf("/api/suppliers/%d", testCase.id), "", nil).
				RequireStatus(t, http.StatusOK).
				Decode(t, &detail)

			testutil.RequireEqual(t, "id", detail.ID, testCase.id)
			testutil.RequireEqual(t, "name", detail.Name, testCase.name)

			if got := productIDs(detail.Products); !slices.Equal(got, testCase.products) {
				t.Fatalf("product ids = %v, want %v", got, testCase.products)
			}
		})
	}
}

// TestSupplierNotFound covers the two rejections of the detail route.
func TestSupplierNotFound(t *testing.T) {
	ts := testutil.NewTestServer(t)

	res := ts.Do(http.MethodGet, "/api/suppliers/999", "", nil).RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "supplier not found")

	res = ts.Do(http.MethodGet, "/api/suppliers/abc", "", nil).RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid supplier id")
}

func productIDs(items []db.Product) []int64 {
	ids := make([]int64, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}
