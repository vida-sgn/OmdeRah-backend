package main

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"omderah-backend/internal/db"
)

// listProducts requests one page of the catalogue and decodes the envelope.
func listProducts(t *testing.T, ts *testServer, values url.Values) listEnvelope[db.Product] {
	t.Helper()

	path := queryPath("/api/products", values)

	return decodeList[db.Product](t, ts.do(http.MethodGet, path, "", nil).
		requireStatus(t, http.StatusOK))
}

// productIDs projects the ids of a product page in the order the API returned.
func productIDs(products []db.Product) []int64 {
	ids := make([]int64, 0, len(products))

	for _, product := range products {
		ids = append(ids, product.ID)
	}

	return ids
}

// TestProductsSearch covers q, which matches the title, the supplier name and
// the province like the search page's matchesQuery.
func TestProductsSearch(t *testing.T) {
	ts := newTestServer(t)

	envelope := listProducts(t, ts, url.Values{"q": {"برنج"}})
	requireEqual(t, "total", envelope.Total, 6)

	for _, product := range envelope.Items {
		if !strings.Contains(product.Title, "برنج") {
			t.Errorf("product %d (%q) does not match the query", product.ID, product.Title)
		}
	}

	// The province is searched too: the two Gilan rows.
	requireEqual(t, "province match", listProducts(t, ts, url.Values{"q": {"گیلان"}}).Total, 2)
	// Nothing matches this one.
	requireEqual(t, "no match", listProducts(t, ts, url.Values{"q": {"کامیون"}}).Total, 0)
}

// TestProductsProvinceFilter covers the exact province match of the sidebar.
func TestProductsProvinceFilter(t *testing.T) {
	ts := newTestServer(t)

	cases := []struct {
		province string
		total    int
		ids      []int64
	}{
		{"مازندران", 3, []int64{1, 3, 4}},
		{"تهران", 3, []int64{6, 8, 9}},
		{"گیلان", 2, []int64{2, 5}},
		{"کرمان", 1, []int64{7}},
		{"یزد", 0, nil},
	}

	for _, testCase := range cases {
		envelope := listProducts(t, ts, url.Values{"province": {testCase.province}})
		requireEqual(t, "total of "+testCase.province, envelope.Total, testCase.total)

		if testCase.ids != nil && !slices.Equal(productIDs(envelope.Items), testCase.ids) {
			t.Errorf("%s ids = %v, want %v", testCase.province, productIDs(envelope.Items), testCase.ids)
		}
	}
}

// TestProductsPriceRange covers min_price and max_price, both inclusive.
func TestProductsPriceRange(t *testing.T) {
	ts := newTestServer(t)

	cases := []struct {
		name   string
		values url.Values
		total  int
	}{
		{"min_price", url.Values{"min_price": {"100000"}}, 5},
		{"max_price", url.Values{"max_price": {"100000"}}, 4},
		{"both", url.Values{"min_price": {"80000"}, "max_price": {"100000"}}, 3},
		{"above every price", url.Values{"min_price": {"200000"}}, 2},
	}

	for _, testCase := range cases {
		requireEqual(t, testCase.name, listProducts(t, ts, testCase.values).Total, testCase.total)
	}
}

// TestProductsMinOrder covers min_order: it keeps products whose minimum order
// fits the requested volume, and "none" disables the filter.
func TestProductsMinOrder(t *testing.T) {
	ts := newTestServer(t)

	requireEqual(t, "min_order=100", listProducts(t, ts, url.Values{"min_order": {"100"}}).Total, 4)
	requireEqual(t, "min_order=500", listProducts(t, ts, url.Values{"min_order": {"500"}}).Total, 8)
	requireEqual(t, "min_order=none", listProducts(t, ts, url.Values{"min_order": {"none"}}).Total, 9)
}

// TestProductsReadyToShip covers the flag of the "آماده ارسال" toggle.
func TestProductsReadyToShip(t *testing.T) {
	ts := newTestServer(t)

	envelope := listProducts(t, ts, url.Values{"ready_to_ship": {"1"}})
	requireEqual(t, "total", envelope.Total, 7)

	for _, product := range envelope.Items {
		if !product.ReadyToShip {
			t.Errorf("product %d is not ready to ship", product.ID)
		}
	}

	requireEqual(t, "true", listProducts(t, ts, url.Values{"ready_to_ship": {"true"}}).Total, 7)
	requireEqual(t, "unset", listProducts(t, ts, nil).Total, 9)
}

// TestProductsSort covers the four sort keys and the fallback of an unknown one.
func TestProductsSort(t *testing.T) {
	ts := newTestServer(t)

	cheapest := listProducts(t, ts, url.Values{"sort": {"cheapest"}})
	requireEqual(t, "cheapest first id", cheapest.Items[0].ID, int64(9))
	requireEqual(t, "cheapest last id", cheapest.Items[len(cheapest.Items)-1].ID, int64(8))

	expensive := listProducts(t, ts, url.Values{"sort": {"expensive"}})
	requireEqual(t, "expensive first id", expensive.Items[0].ID, int64(8))
	requireEqual(t, "expensive last id", expensive.Items[len(expensive.Items)-1].ID, int64(9))

	// 4.9 first; the two 4.8 rows keep their catalogue order.
	rating := listProducts(t, ts, url.Values{"sort": {"rating"}})
	if want := []int64{1, 2, 5}; !slices.Equal(productIDs(rating.Items)[:3], want) {
		t.Errorf("rating order = %v, want it to start with %v", productIDs(rating.Items), want)
	}

	unknown := listProducts(t, ts, url.Values{"sort": {"bogus"}})
	requireEqual(t, "fallback first id", unknown.Items[0].ID, int64(1))
}

// TestProductsPagination covers the page window of the catalogue.
func TestProductsPagination(t *testing.T) {
	ts := newTestServer(t)

	envelope := listProducts(t, ts, url.Values{"per_page": {"4"}, "page": {"3"}})
	requireEqual(t, "total", envelope.Total, 9)
	requireEqual(t, "total_pages", envelope.TotalPages, 3)
	requireEqual(t, "page", envelope.Page, 3)
	if want := []int64{9}; !slices.Equal(productIDs(envelope.Items), want) {
		t.Errorf("ids = %v, want %v", productIDs(envelope.Items), want)
	}
}

// TestProductDetail covers the single-product route.
func TestProductDetail(t *testing.T) {
	ts := newTestServer(t)

	var product db.Product
	ts.do(http.MethodGet, "/api/products/1", "", nil).
		requireStatus(t, http.StatusOK).
		decode(t, &product)

	requireEqual(t, "id", product.ID, int64(1))
	requireEqual(t, "title", product.Title, "برنج طارم هاشمی درجه یک")
	requireEqual(t, "supplier", product.SupplierName, "شالیکوبی خوشه طلایی")
	requireEqual(t, "province", product.Province, "مازندران")
	requireEqual(t, "price_from", product.PriceFrom, int64(128000))
	requireEqual(t, "min_order_value", product.MinOrderValue, int64(500))
	requireEqual(t, "min_order_label", product.MinOrderLabel, "۵۰۰ کیلوگرم")
	requireEqual(t, "ready_to_ship", product.ReadyToShip, true)
	requireEqual(t, "rating", product.RatingValue, 4.9)
	requireEqual(t, "category", product.Category, db.CategoryAgriculture)

	// The seeded catalogue rows belong to nobody.
	if product.CreatedBy != nil {
		t.Errorf("created_by = %d, want null", *product.CreatedBy)
	}

	res := ts.do(http.MethodGet, "/api/products/999", "", nil).requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "product not found")

	res = ts.do(http.MethodGet, "/api/products/abc", "", nil).requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid product id")
}

// TestProductsCategoryFilter covers the exact match of the homepage category
// cards: a known category keeps only its own rows and an unknown value is an
// empty page, never an error.
func TestProductsCategoryFilter(t *testing.T) {
	ts := newTestServer(t)

	cases := []struct {
		category string
		total    int
		ids      []int64
	}{
		{db.CategoryAgriculture, 7, []int64{1, 2, 3, 4, 5, 6, 7}},
		{db.CategoryElectronics, 1, []int64{8}},
		{db.CategoryRawMaterials, 1, []int64{9}},
		{"nope", 0, nil},
	}

	for _, testCase := range cases {
		envelope := listProducts(t, ts, url.Values{"category": {testCase.category}})
		requireEqual(t, "total of "+testCase.category, envelope.Total, testCase.total)

		if testCase.ids != nil && !slices.Equal(productIDs(envelope.Items), testCase.ids) {
			t.Errorf("%s ids = %v, want %v", testCase.category, productIDs(envelope.Items), testCase.ids)
		}
	}

	// Every returned row carries the category that was asked for.
	for _, product := range listProducts(t, ts, url.Values{"category": {db.CategoryAgriculture}}).Items {
		requireEqual(t, "product category", product.Category, db.CategoryAgriculture)
	}

	// The filter composes with the other parameters of the sidebar.
	requireEqual(t, "category + province",
		listProducts(t, ts, url.Values{"category": {db.CategoryAgriculture}, "province": {"گیلان"}}).Total, 2)
}

// TestProductFacets covers the live counts of the search sidebar: they are
// computed from the products table, so they equal the filtered totals.
func TestProductFacets(t *testing.T) {
	ts := newTestServer(t)

	var facets db.ProductFacets
	ts.do(http.MethodGet, "/api/products/facets", "", nil).
		requireStatus(t, http.StatusOK).
		decode(t, &facets)

	// Nine products, three of them in Mazandaran.
	provinces := make(map[string]int, len(facets.Provinces))
	for _, facet := range facets.Provinces {
		provinces[facet.Name] = facet.Count
	}
	requireEqual(t, "provinces", len(facets.Provinces), 4)
	requireEqual(t, "province مازندران", provinces["مازندران"], 3)
	requireEqual(t, "province تهران", provinces["تهران"], 3)
	requireEqual(t, "province گیلان", provinces["گیلان"], 2)
	requireEqual(t, "province کرمان", provinces["کرمان"], 1)

	categories := make(map[string]int, len(facets.Categories))
	for _, facet := range facets.Categories {
		categories[facet.Name] = facet.Count
	}
	requireEqual(t, "categories", len(facets.Categories), 3)
	requireEqual(t, "category کشاورزی و غذایی", categories[db.CategoryAgriculture], 7)
	requireEqual(t, "category کالای الکترونیک", categories[db.CategoryElectronics], 1)
	requireEqual(t, "category مواد اولیه", categories[db.CategoryRawMaterials], 1)

	// The counts always agree with the list they describe.
	for _, facet := range facets.Provinces {
		total := listProducts(t, ts, url.Values{"province": {facet.Name}}).Total
		requireEqual(t, "total of "+facet.Name, total, facet.Count)
	}
	for _, facet := range facets.Categories {
		total := listProducts(t, ts, url.Values{"category": {facet.Name}}).Total
		requireEqual(t, "total of "+facet.Name, total, facet.Count)
	}
}
