// Package db owns the SQLite database file, its schema and the seed rows that
// back the OmdeRah marketplace categories.
package db

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // registers the pure Go "sqlite" driver
)

// Category is a top-level marketplace category as exposed by the API.
type Category struct {
	ID           int64  `json:"id"`
	Slug         string `json:"slug"`
	Title        string `json:"title"`
	ProductCount int64  `json:"product_count"`
}

// Store wraps the SQLite connection pool.
type Store struct {
	conn *sql.DB
}

// seedCategory is one row of the first-run seed data.
type seedCategory struct {
	slug         string
	title        string
	productCount int64
}

// schema is applied on every start; it is idempotent.
const schema = `
CREATE TABLE IF NOT EXISTS categories (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	slug          TEXT    NOT NULL UNIQUE,
	title         TEXT    NOT NULL,
	product_count INTEGER NOT NULL DEFAULT 0,
	sort_order    INTEGER NOT NULL DEFAULT 0
);
`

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

// Open opens (creating it when missing) the SQLite database at path, applies the
// schema and seeds the category rows on first run.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", path)

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}

	// A single connection keeps this simple scaffold free of SQLITE_BUSY.
	conn.SetMaxOpenConns(1)

	store := &Store{conn: conn}
	if err := store.migrate(context.Background()); err != nil {
		conn.Close()
		return nil, err
	}

	return store, nil
}

// Close releases the underlying connection pool.
func (s *Store) Close() error {
	return s.conn.Close()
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

// migrate creates the schema and inserts the seed rows that are still missing.
func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("create categories table: %w", err)
	}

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

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}

	return nil
}
