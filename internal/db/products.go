package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Product is a wholesale product as exposed by the API.
//
// The supplier is denormalised onto the row (name + location) because the
// catalogue is a fixed seed; the suppliers table exists for the supplier
// endpoints.
const (
	ProductStatusPending  = "pending"
	ProductStatusApproved = "approved"
	ProductStatusHidden   = "hidden"
)

type Product struct {
	ID               int64  `json:"id"`
	Title            string `json:"title"`
	SupplierName     string `json:"supplier_name"`
	SupplierLocation string `json:"supplier_location"`
	Province         string `json:"province"`
	// Category is the title of one GET /api/categories row, so the search page
	// can filter on it; an uncategorised product keeps "".
	Category      string  `json:"category"`
	MinOrderValue int64   `json:"min_order_value"`
	MinOrderLabel string  `json:"min_order_label"`
	PriceFrom     int64   `json:"price_from"`
	Unit          string  `json:"unit"`
	Badge         string  `json:"badge"`
	BadgeVariant  string  `json:"badge_variant"`
	ImageURL      string  `json:"image_url"`
	RatingValue   float64 `json:"rating_value"`
	ReadyToShip   bool    `json:"ready_to_ship"`
	// CreatedBy is the seller account that published the product through
	// POST /api/seller/products; the seeded catalogue rows leave it null.
	CreatedBy *int64 `json:"created_by"`
	Status    string `json:"status"`
}

// NewProduct is the row POST /api/seller/products writes. The supplier fields
// come from the caller's supplier registration and the mutable display fields
// from the request body.
type NewProduct struct {
	Title            string
	SupplierName     string
	SupplierLocation string
	Province         string
	Category         string
	MinOrderValue    int64
	MinOrderLabel    string
	PriceFrom        int64
	Unit             string
	Badge            string
	ImageURL         string
	CreatedBy        int64
}

// ProductQuery holds the supported list filters; the zero value means "no
// filter" and the sort key falls back to "relevant".
type ProductQuery struct {
	Search             string
	Province           string
	Category           string
	Status             string
	IncludeAllStatuses bool
	MinPrice           int64
	MaxPrice           int64
	MinOrder           int64
	ReadyToShip        bool
	Sort               string
	Limit              int
	Offset             int
}

// Sort keys accepted by the products endpoint, mapped to fixed ORDER BY
// fragments so that user input never reaches the SQL string.
var productSorts = map[string]string{
	"relevant":  "id ASC",
	"cheapest":  "price_from ASC, id ASC",
	"expensive": "price_from DESC, id ASC",
	"rating":    "rating_value DESC, id ASC",
}

// productColumns is shared by the list and single-row queries so the scan order
// stays in sync with the SELECT.
const productColumns = `id, title, supplier_name, supplier_location, province,
	min_order_value, min_order_label, price_from, unit, badge, badge_variant,
	image_url, rating_value, ready_to_ship, created_by, category, status`

// Catalogue categories of the seeded rows, spelled exactly like the titles the
// categories seeder writes, so GET /api/products?category= matches them.
// The seeded catalogue is food (ids 1-7), one laptop (id 8) and one raw
// material (id 9); see backend/README.md for the full mapping.
const (
	CategoryAgriculture  = "کشاورزی و غذایی"
	CategoryElectronics  = "کالای الکترونیک"
	CategoryRawMaterials = "مواد اولیه"
)

// seedProducts merges both frontend arrays, de-duplicated by id.
//
// ids 1-6 come from components/search/SearchResults.tsx (the fuller rows, with
// province/rating/minOrderValue/minPrice/readyToShip). ids 7-9 are the products
// that only exist on the home page (app/(main)/page.tsx); they keep their data
// but continue the id sequence, because ids 2-4 of that array describe
// different products than ids 2-4 of the search array.
var seedProducts = []Product{
	{
		ID: 1, Title: "برنج طارم هاشمی درجه یک", Category: CategoryAgriculture,
		SupplierName: "شالیکوبی خوشه طلایی", SupplierLocation: "مازندران · بابل", Province: "مازندران",
		MinOrderValue: 500, MinOrderLabel: "۵۰۰ کیلوگرم", PriceFrom: 128000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال · ۲ روزه", BadgeVariant: "success", RatingValue: 4.9, ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1586201375761-83865001e31c?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 2, Title: "برنج صدری دم‌سیاه گیلان", Category: CategoryAgriculture,
		SupplierName: "بازرگانی برنج شمال", SupplierLocation: "گیلان · رشت", Province: "گیلان",
		MinOrderValue: 300, MinOrderLabel: "۳۰۰ کیلوگرم", PriceFrom: 158000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال · ۳ روزه", BadgeVariant: "success", RatingValue: 4.8, ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1536304993881-ff6e9eefa2a6?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 3, Title: "برنج فجر سورت‌شده", Category: CategoryAgriculture,
		SupplierName: "تعاونی شالیکاران خزر", SupplierLocation: "مازندران · آمل", Province: "مازندران",
		MinOrderValue: 500, MinOrderLabel: "۵۰۰ کیلوگرم", PriceFrom: 95000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال · ۲ روزه", BadgeVariant: "success", RatingValue: 4.7, ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1516684732162-798a0062be99?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 4, Title: "برنج شیرودی ممتاز", Category: CategoryAgriculture,
		SupplierName: "شالیکوبی دانه سفید", SupplierLocation: "مازندران · تنکابن", Province: "مازندران",
		MinOrderValue: 200, MinOrderLabel: "۲۰۰ کیلوگرم", PriceFrom: 88000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال · ۱ روزه", BadgeVariant: "success", RatingValue: 4.6, ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1613728913293-c99bb00ef39c?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 5, Title: "برنج طارم محلی معطر", Category: CategoryAgriculture,
		SupplierName: "بازرگانی کشت سبز", SupplierLocation: "گیلان · لاهیجان", Province: "گیلان",
		MinOrderValue: 100, MinOrderLabel: "۱۰۰ کیلوگرم", PriceFrom: 140000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال · ۲ روزه", BadgeVariant: "success", RatingValue: 4.8, ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1586201375761-83865001e31c?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 6, Title: "برنج نیم‌دانه هاشمی", Category: CategoryAgriculture,
		SupplierName: "عمده‌فروشی دانه سبز", SupplierLocation: "تهران · بازار مولوی", Province: "تهران",
		MinOrderValue: 100, MinOrderLabel: "۱۰۰ کیلوگرم", PriceFrom: 80000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال · امروز", BadgeVariant: "success", RatingValue: 4.7, ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1516684732162-798a0062be99?auto=format&fit=crop&w=600&q=80",
	},
	{
		// Home page id 1 is the same product as id 1 above, so it is folded into
		// that row instead of being inserted twice.
		ID: 7, Title: "پسته اکبری صادراتی", Category: CategoryAgriculture,
		SupplierName: "خشکبار سبز کرمان", SupplierLocation: "کرمان", Province: "کرمان",
		MinOrderValue: 100, MinOrderLabel: "۱۰۰ کیلوگرم", PriceFrom: 840000, Unit: "تومان / کیلوگرم",
		Badge: "کیفیت صادراتی", BadgeVariant: "success",
		ImageURL: "https://images.unsplash.com/photo-1615485290382-441e4d049cb5?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 8, Title: "لپ‌تاپ لنوو ThinkBook 15", Category: CategoryElectronics,
		SupplierName: "تجارت دیجیتال آریا", SupplierLocation: "تهران", Province: "تهران",
		MinOrderValue: 10, MinOrderLabel: "۱۰ دستگاه", PriceFrom: 32500000, Unit: "تومان / دستگاه",
		Badge: "قیمت همکاری", BadgeVariant: "info",
		ImageURL: "https://images.unsplash.com/photo-1496181133206-80ce9b88a853?auto=format&fit=crop&w=600&q=80",
	},
	{
		ID: 9, Title: "گرانول پلی‌اتیلن بادی HDPE", Category: CategoryRawMaterials,
		SupplierName: "پترو پلیمر پارس", SupplierLocation: "تهران", Province: "تهران",
		// "۱ تن" is stored as 1000 so it stays comparable with the kg-based
		// min_order filter used by the search page.
		MinOrderValue: 1000, MinOrderLabel: "۱ تن", PriceFrom: 68000, Unit: "تومان / کیلوگرم",
		Badge: "آماده ارسال", BadgeVariant: "success", ReadyToShip: true,
		ImageURL: "https://images.unsplash.com/photo-1587293852726-70cdb56c2866?auto=format&fit=crop&w=600&q=80",
	},
}

// ensureProducts inserts the seed rows that are still missing and backfills the
// category of every seed row that has none yet, so a database created before
// the category column existed gains the mapping without a rebuild.
func ensureProducts(ctx context.Context, tx *sql.Tx) error {
	const insert = `
		INSERT INTO products (id, title, supplier_name, supplier_location, province, category,
			min_order_value, min_order_label, price_from, unit, badge, badge_variant,
			image_url, rating_value, ready_to_ship)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`

	// A category is only written when the row has none, so a value changed on
	// purpose is never overwritten on the next start.
	const backfill = `UPDATE products SET category = ? WHERE id = ? AND category = ''`

	for _, product := range seedProducts {
		_, err := tx.ExecContext(ctx, insert,
			product.ID, product.Title, product.SupplierName, product.SupplierLocation, product.Province,
			product.Category,
			product.MinOrderValue, product.MinOrderLabel, product.PriceFrom, product.Unit, product.Badge,
			product.BadgeVariant, product.ImageURL, product.RatingValue, product.ReadyToShip,
		)
		if err != nil {
			return fmt.Errorf("seed product %d: %w", product.ID, err)
		}

		if _, err := tx.ExecContext(ctx, backfill, product.Category, product.ID); err != nil {
			return fmt.Errorf("categorise product %d: %w", product.ID, err)
		}
	}

	return nil
}

// conditions renders the WHERE clause for the query filters.
func (q ProductQuery) conditions() (string, []any) {
	var builder queryBuilder

	if q.Search != "" {
		// Matches the frontend's matchesQuery: title, supplier name or province.
		pattern := "%" + escapeLike(q.Search) + "%"
		builder.add(
			`(title LIKE ? ESCAPE '\' OR supplier_name LIKE ? ESCAPE '\' OR province LIKE ? ESCAPE '\')`,
			pattern, pattern, pattern,
		)
	}
	if q.Province != "" {
		builder.add("province = ?", q.Province)
	}
	if q.Category != "" {
		// An exact match: an unknown category simply matches no row.
		builder.add("category = ?", q.Category)
	}
	if q.MinPrice > 0 {
		builder.add("price_from >= ?", q.MinPrice)
	}
	if q.MaxPrice > 0 {
		builder.add("price_from <= ?", q.MaxPrice)
	}
	if q.MinOrder > 0 {
		builder.add("min_order_value <= ?", q.MinOrder)
	}
	if q.ReadyToShip {
		builder.add("ready_to_ship = 1")
	}
	if q.Status != "" {
		builder.add("status = ?", q.Status)
	} else if !q.IncludeAllStatuses {
		builder.add("status = ?", ProductStatusApproved)
	}

	return builder.where(), builder.args
}

// Products returns one page of matching products plus the unpaged total.
func (s *Store) Products(ctx context.Context, q ProductQuery) ([]Product, int, error) {
	where, args := q.conditions()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM products"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count products: %w", err)
	}

	orderBy, ok := productSorts[q.Sort]
	if !ok {
		orderBy = productSorts["relevant"]
	}

	query := "SELECT " + productColumns + " FROM products" + where + " ORDER BY " + orderBy + " LIMIT ? OFFSET ?"

	builder := queryBuilder{args: args}
	rows, err := s.conn.QueryContext(ctx, query, builder.page(q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query products: %w", err)
	}
	defer rows.Close()

	products := make([]Product, 0, q.Limit)
	for rows.Next() {
		product, err := scanProduct(rows)
		if err != nil {
			return nil, 0, err
		}
		products = append(products, product)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate products: %w", err)
	}

	return products, total, nil
}

// CreateProduct inserts one product published by a seller and returns the
// stored row. The id is assigned by SQLite; the rating starts at 0 and the
// product is not marked ready to ship, because neither is known at creation
// time.
func (s *Store) CreateProduct(ctx context.Context, product NewProduct) (Product, error) {
	const insert = `
		INSERT INTO products (title, supplier_name, supplier_location, province, category,
			min_order_value, min_order_label, price_from, unit, badge, badge_variant,
			image_url, rating_value, ready_to_ship, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, 0, 0, ?)`

	result, err := s.conn.ExecContext(ctx, insert,
		product.Title, product.SupplierName, product.SupplierLocation, product.Province, product.Category,
		product.MinOrderValue, product.MinOrderLabel, product.PriceFrom, product.Unit,
		product.Badge, product.ImageURL, product.CreatedBy,
	)
	if err != nil {
		return Product{}, fmt.Errorf("insert product %q: %w", product.Title, err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return Product{}, fmt.Errorf("read id of product %q: %w", product.Title, err)
	}

	created, err := s.Product(ctx, id)
	if err != nil {
		return Product{}, err
	}

	return created, nil
}

// SellerProducts returns one page of the products published by one seller plus
// the unpaged total, newest first.
func (s *Store) SellerProducts(ctx context.Context, sellerID int64, limit, offset int) ([]Product, int, error) {
	const where = " WHERE created_by = ?"

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM products"+where, sellerID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count products of seller %d: %w", sellerID, err)
	}

	query := "SELECT " + productColumns + " FROM products" + where + " ORDER BY id DESC LIMIT ? OFFSET ?"

	rows, err := s.conn.QueryContext(ctx, query, sellerID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query products of seller %d: %w", sellerID, err)
	}
	defer rows.Close()

	products := make([]Product, 0, limit)
	for rows.Next() {
		product, err := scanProduct(rows)
		if err != nil {
			return nil, 0, err
		}
		products = append(products, product)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate products of seller %d: %w", sellerID, err)
	}

	return products, total, nil
}

// Product returns a single product, or ErrNotFound when the id is unknown.
func (s *Store) Product(ctx context.Context, id int64) (Product, error) {
	query := "SELECT " + productColumns + " FROM products WHERE id = ?"

	product, err := scanProduct(s.conn.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Product{}, ErrNotFound
	}
	if err != nil {
		return Product{}, fmt.Errorf("query product %d: %w", id, err)
	}

	return product, nil
}

// scanProduct reads one row selected with productColumns.
func scanProduct(row interface{ Scan(...any) error }) (Product, error) {
	var (
		product   Product
		createdBy sql.NullInt64
	)

	err := row.Scan(
		&product.ID, &product.Title, &product.SupplierName, &product.SupplierLocation, &product.Province,
		&product.MinOrderValue, &product.MinOrderLabel, &product.PriceFrom, &product.Unit, &product.Badge,
		&product.BadgeVariant, &product.ImageURL, &product.RatingValue, &product.ReadyToShip, &createdBy,
		&product.Category, &product.Status,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Product{}, err
		}
		return Product{}, fmt.Errorf("scan product: %w", err)
	}

	if createdBy.Valid {
		product.CreatedBy = &createdBy.Int64
	}

	return product, nil
}

// Facet is one entry of the live filter counts: a stored value and how many
// products carry it.
type Facet struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// ProductFacets are the live filter counts of the search page
// (GET /api/products/facets).
type ProductFacets struct {
	Provinces  []Facet `json:"provinces"`
	Categories []Facet `json:"categories"`
}

// Facets counts the catalogue per province and per category. The counts are
// computed from the products table on every call, so a product published by a
// seller shows up in them immediately; empty values are left out.
func (s *Store) ProductFacets(ctx context.Context) (ProductFacets, error) {
	provinces, err := s.productFacets(ctx, "province")
	if err != nil {
		return ProductFacets{}, err
	}

	categories, err := s.productFacets(ctx, "category")
	if err != nil {
		return ProductFacets{}, err
	}

	return ProductFacets{Provinces: provinces, Categories: categories}, nil
}

// productFacets groups the catalogue by one of the two facet columns; the
// column is always a fixed literal of this file, never user input.
func (s *Store) productFacets(ctx context.Context, column string) ([]Facet, error) {
	query := `SELECT ` + column + `, COUNT(*) FROM products WHERE status = ? AND ` + column + ` <> ''
		GROUP BY ` + column + ` ORDER BY COUNT(*) DESC, ` + column + ` ASC`

	rows, err := s.conn.QueryContext(ctx, query, ProductStatusApproved)
	if err != nil {
		return nil, fmt.Errorf("query %s facets: %w", column, err)
	}
	defer rows.Close()

	facets := make([]Facet, 0, 8)
	for rows.Next() {
		var facet Facet
		if err := rows.Scan(&facet.Name, &facet.Count); err != nil {
			return nil, fmt.Errorf("scan %s facet: %w", column, err)
		}
		facets = append(facets, facet)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s facets: %w", column, err)
	}

	return facets, nil
}

// escapeLike neutralises the LIKE wildcards in user input.
func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

	return replacer.Replace(value)
}
