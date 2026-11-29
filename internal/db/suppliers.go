package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Supplier is a verified wholesale supplier as exposed by the API.
type Supplier struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	ResponseTime  string  `json:"response_time"`
	Experience    string  `json:"experience"`
	ProductsCount int64   `json:"products_count"`
	Rating        float64 `json:"rating"`
	ImageURL      string  `json:"image_url"`
	Province      string  `json:"province"`
	City          string  `json:"city"`
}

// SupplierDetail is a supplier together with the products it supplies.
type SupplierDetail struct {
	Supplier
	Products []Product `json:"products"`
}

// seedSuppliers mirrors the SUPPLIERS array of the home page
// (app/(main)/page.tsx). That array only carries a single location token per
// supplier ("… · کرمان"), so it fills both province and city.
var seedSuppliers = []Supplier{
	{
		ID: 1, Name: "خشکبار سبز کرمان",
		Description:  "پسته، مغزها و خشکبار صادراتی · کرمان",
		ResponseTime: "پاسخ‌گویی معمولاً در کمتر از ۲ ساعت",
		Experience:   "۹ سال سابقه فعالیت", ProductsCount: 64, Rating: 4.8,
		ImageURL: "https://images.unsplash.com/photo-1500382017468-9049fed747ef?auto=format&fit=crop&w=600&q=80",
		Province: "کرمان", City: "کرمان",
	},
	{
		ID: 2, Name: "تجارت دیجیتال آریا",
		Description:  "تأمین عمده لپ‌تاپ و تجهیزات دیجیتال · تهران",
		ResponseTime: "پاسخ‌گویی معمولاً در کمتر از ۳ ساعت",
		Experience:   "۵ سال سابقه فعالیت", ProductsCount: 120, Rating: 4.9,
		ImageURL: "https://images.unsplash.com/photo-1586528116311-ad8dd3c8310d?auto=format&fit=crop&w=600&q=80",
		Province: "تهران", City: "تهران",
	},
	{
		ID: 3, Name: "پترو پلیمر پارس",
		Description:  "مواد اولیه و گرانول‌های پلیمری · تهران",
		ResponseTime: "پاسخ‌گویی معمولاً در کمتر از ۴ ساعت",
		Experience:   "۷ سال سابقه فعالیت", ProductsCount: 86, Rating: 4.8,
		ImageURL: "https://images.unsplash.com/photo-1513828583688-c52646db42da?auto=format&fit=crop&w=600&q=80",
		Province: "تهران", City: "تهران",
	},
}

// supplierColumns is shared by the list and single-row queries so the scan order
// stays in sync with the SELECT.
const supplierColumns = `id, name, description, response_time, experience,
	products_count, rating, image_url, province, city`

// ensureSuppliers inserts the seed rows that are still missing.
func ensureSuppliers(ctx context.Context, tx *sql.Tx) error {
	const insert = `
		INSERT INTO suppliers (id, name, description, response_time, experience,
			products_count, rating, image_url, province, city)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`

	for _, supplier := range seedSuppliers {
		_, err := tx.ExecContext(ctx, insert,
			supplier.ID, supplier.Name, supplier.Description, supplier.ResponseTime, supplier.Experience,
			supplier.ProductsCount, supplier.Rating, supplier.ImageURL, supplier.Province, supplier.City,
		)
		if err != nil {
			return fmt.Errorf("seed supplier %d: %w", supplier.ID, err)
		}
	}

	return nil
}

// Suppliers returns one page of suppliers plus the unpaged total.
func (s *Store) Suppliers(ctx context.Context, limit, offset int) ([]Supplier, int, error) {
	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM suppliers").Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count suppliers: %w", err)
	}

	query := "SELECT " + supplierColumns + " FROM suppliers ORDER BY id LIMIT ? OFFSET ?"

	rows, err := s.conn.QueryContext(ctx, query, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query suppliers: %w", err)
	}
	defer rows.Close()

	suppliers := make([]Supplier, 0, limit)
	for rows.Next() {
		supplier, err := scanSupplier(rows)
		if err != nil {
			return nil, 0, err
		}
		suppliers = append(suppliers, supplier)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate suppliers: %w", err)
	}

	return suppliers, total, nil
}

// Supplier returns a supplier with its products, or ErrNotFound when the id is
// unknown. Products are linked through the denormalised supplier name.
func (s *Store) Supplier(ctx context.Context, id int64) (SupplierDetail, error) {
	query := "SELECT " + supplierColumns + " FROM suppliers WHERE id = ?"

	supplier, err := scanSupplier(s.conn.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return SupplierDetail{}, ErrNotFound
	}
	if err != nil {
		return SupplierDetail{}, fmt.Errorf("query supplier %d: %w", id, err)
	}

	products, err := s.productsBySupplier(ctx, supplier.Name)
	if err != nil {
		return SupplierDetail{}, err
	}

	return SupplierDetail{Supplier: supplier, Products: products}, nil
}

// productsBySupplier returns every approved product of one supplier, in catalogue order.
func (s *Store) productsBySupplier(ctx context.Context, supplierName string) ([]Product, error) {
	query := "SELECT " + productColumns + " FROM products WHERE supplier_name = ? AND status = ? ORDER BY id"

	rows, err := s.conn.QueryContext(ctx, query, supplierName, ProductStatusApproved)
	if err != nil {
		return nil, fmt.Errorf("query products of %q: %w", supplierName, err)
	}
	defer rows.Close()

	products := make([]Product, 0, 4)
	for rows.Next() {
		product, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		products = append(products, product)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate products of %q: %w", supplierName, err)
	}

	return products, nil
}

// scanSupplier reads one row selected with supplierColumns.
func scanSupplier(row interface{ Scan(...any) error }) (Supplier, error) {
	var supplier Supplier
	err := row.Scan(
		&supplier.ID, &supplier.Name, &supplier.Description, &supplier.ResponseTime, &supplier.Experience,
		&supplier.ProductsCount, &supplier.Rating, &supplier.ImageURL, &supplier.Province, &supplier.City,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Supplier{}, err
		}
		return Supplier{}, fmt.Errorf("scan supplier: %w", err)
	}

	return supplier, nil
}
