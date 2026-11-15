package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SavedProduct is one bookmark of the product page: the product row plus the
// moment the buyer saved it (unix seconds).
type SavedProduct struct {
	Product
	SavedAt int64 `json:"saved_at"`
}

// savedProductColumns qualifies productColumns with the products table, keeping
// its order; saved_at comes first, so one row carries both the bookmark and the
// product. The scan order of scanSavedProduct follows this list.
const savedProductColumns = `saved_products.saved_at, products.id, products.title,
	products.supplier_name, products.supplier_location, products.province,
	products.min_order_value, products.min_order_label, products.price_from, products.unit,
	products.badge, products.badge_variant, products.image_url, products.rating_value,
	products.ready_to_ship, products.created_by, products.category`

// SaveProduct bookmarks a product for a buyer and returns the stored row. saved
// is false when the pair was already stored, because the UNIQUE (buyer_id,
// product_id) constraint turns the second attempt into a no-op instead of an
// error; the handler reports that as 409.
func (s *Store) SaveProduct(ctx context.Context, buyerID, productID, now int64) (SavedProduct, bool, error) {
	const insert = `
		INSERT INTO saved_products (buyer_id, product_id, saved_at)
		VALUES (?, ?, ?)
		ON CONFLICT (buyer_id, product_id) DO NOTHING`

	result, err := s.conn.ExecContext(ctx, insert, buyerID, productID, now)
	if err != nil {
		return SavedProduct{}, false, fmt.Errorf("save product %d for buyer %d: %w", productID, buyerID, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return SavedProduct{}, false, fmt.Errorf("count saved product %d of buyer %d: %w", productID, buyerID, err)
	}
	if affected == 0 {
		return SavedProduct{}, false, nil
	}

	product, err := s.Product(ctx, productID)
	if err != nil {
		return SavedProduct{}, true, err
	}

	return SavedProduct{Product: product, SavedAt: now}, true, nil
}

// RemoveSavedProduct drops one bookmark. removed is false when the buyer had not
// saved the product, which the handler reports as 404.
func (s *Store) RemoveSavedProduct(ctx context.Context, buyerID, productID int64) (bool, error) {
	const query = `DELETE FROM saved_products WHERE buyer_id = ? AND product_id = ?`

	result, err := s.conn.ExecContext(ctx, query, buyerID, productID)
	if err != nil {
		return false, fmt.Errorf("remove saved product %d of buyer %d: %w", productID, buyerID, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count removed product %d of buyer %d: %w", productID, buyerID, err)
	}

	return affected == 1, nil
}

// SavedProducts returns one page of a buyer's bookmarks, newest first, plus the
// unpaged total.
func (s *Store) SavedProducts(ctx context.Context, buyerID int64, limit, offset int) ([]SavedProduct, int, error) {
	const where = ` WHERE saved_products.buyer_id = ?`

	var total int
	countQuery := `SELECT COUNT(*) FROM saved_products` + where
	if err := s.conn.QueryRowContext(ctx, countQuery, buyerID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count saved products of buyer %d: %w", buyerID, err)
	}

	query := `SELECT ` + savedProductColumns + `
		FROM saved_products
		JOIN products ON products.id = saved_products.product_id` + where + `
		ORDER BY saved_products.saved_at DESC, saved_products.id DESC
		LIMIT ? OFFSET ?`

	rows, err := s.conn.QueryContext(ctx, query, buyerID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query saved products of buyer %d: %w", buyerID, err)
	}
	defer rows.Close()

	saved := make([]SavedProduct, 0, limit)
	for rows.Next() {
		product, err := scanSavedProduct(rows)
		if err != nil {
			return nil, 0, err
		}
		saved = append(saved, product)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate saved products of buyer %d: %w", buyerID, err)
	}

	return saved, total, nil
}

// IsProductSaved reports whether the buyer already bookmarked the product; the
// product page uses it to render the bookmark filled on load.
func (s *Store) IsProductSaved(ctx context.Context, buyerID, productID int64) (bool, error) {
	const query = `SELECT COUNT(*) FROM saved_products WHERE buyer_id = ? AND product_id = ?`

	var count int
	if err := s.conn.QueryRowContext(ctx, query, buyerID, productID).Scan(&count); err != nil {
		return false, fmt.Errorf("check saved product %d of buyer %d: %w", productID, buyerID, err)
	}

	return count > 0, nil
}

// scanSavedProduct reads one row selected with savedProductColumns; created_by
// stays null for a product that no seller account published.
func scanSavedProduct(row interface{ Scan(...any) error }) (SavedProduct, error) {
	var (
		saved     SavedProduct
		createdBy sql.NullInt64
	)

	err := row.Scan(
		&saved.SavedAt,
		&saved.ID, &saved.Title, &saved.SupplierName, &saved.SupplierLocation, &saved.Province,
		&saved.MinOrderValue, &saved.MinOrderLabel, &saved.PriceFrom, &saved.Unit, &saved.Badge,
		&saved.BadgeVariant, &saved.ImageURL, &saved.RatingValue, &saved.ReadyToShip, &createdBy,
		&saved.Category,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SavedProduct{}, err
		}
		return SavedProduct{}, fmt.Errorf("scan saved product: %w", err)
	}

	if createdBy.Valid {
		saved.CreatedBy = &createdBy.Int64
	}

	return saved, nil
}
