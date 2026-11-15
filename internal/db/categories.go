package db

import (
	"context"
	"database/sql"
	"fmt"
)

// Category is a top-level marketplace category as exposed by the API.
type Category struct {
	ID           int64  `json:"id"`
	Slug         string `json:"slug"`
	Title        string `json:"title"`
	ProductCount int64  `json:"product_count"`
}

// seedCategory is one row of the first-run seed data.
type seedCategory struct {
	slug         string
	title        string
	productCount int64
}

// seedCategories mirrors the eight categories rendered by the home page
// (app/(main)/page.tsx), with the Persian product counts turned into numbers.
var seedCategories = []seedCategory{
	{slug: "agriculture-food", title: "کشاورزی و غذایی", productCount: 23000},
	{slug: "electronics", title: "کالای الکترونیک", productCount: 18500},
	{slug: "raw-materials", title: "مواد اولیه", productCount: 12400},
	{slug: "industrial-machinery", title: "ماشین‌آلات صنعتی", productCount: 5100},
	{slug: "construction-building", title: "ساختمان و مصالح", productCount: 7800},
	{slug: "packaging", title: "بسته‌بندی", productCount: 4600},
	{slug: "apparel-textile", title: "پوشاک و نساجی", productCount: 9200},
	{slug: "other", title: "سایر دسته‌ها", productCount: 4300},
}

// ensureCategories inserts the seed rows that are still missing.
func ensureCategories(ctx context.Context, tx *sql.Tx) error {
	const insert = `
		INSERT INTO categories (slug, title, product_count, sort_order)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (slug) DO NOTHING`

	for order, category := range seedCategories {
		_, err := tx.ExecContext(ctx, insert, category.slug, category.title, category.productCount, order)
		if err != nil {
			return fmt.Errorf("seed category %q: %w", category.slug, err)
		}
	}

	return nil
}

// Categories returns every category in display order.
func (s *Store) Categories(ctx context.Context) ([]Category, error) {
	const query = `
		SELECT id, slug, title, product_count
		FROM categories
		ORDER BY sort_order, id`

	rows, err := s.conn.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	defer rows.Close()

	categories := make([]Category, 0, len(seedCategories))
	for rows.Next() {
		var category Category
		if err := rows.Scan(&category.ID, &category.Slug, &category.Title, &category.ProductCount); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		categories = append(categories, category)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate categories: %w", err)
	}

	return categories, nil
}
