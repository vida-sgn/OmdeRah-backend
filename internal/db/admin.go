package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// AdminDashboardStats holds platform-wide totals and recent activity counts.
type AdminDashboardStats struct {
	TotalUsers                   int `json:"total_users"`
	TotalBuyers                  int `json:"total_buyers"`
	TotalSellers                 int `json:"total_sellers"`
	TotalAdmins                  int `json:"total_admins"`
	PendingSupplierVerifications int `json:"pending_supplier_verifications"`
	TotalProducts                int `json:"total_products"`
	TotalOrders                  int `json:"total_orders"`
	TotalBuyRequests             int `json:"total_buy_requests"`
	RecentUsers7d                int `json:"recent_users_7d"`
	RecentOrders7d               int `json:"recent_orders_7d"`
	RecentBuyRequests7d          int `json:"recent_buy_requests_7d"`
}

// AdminDashboardStats computes aggregate marketplace metrics for the admin panel.
func (s *Store) AdminDashboardStats(ctx context.Context, now int64) (AdminDashboardStats, error) {
	since7d := now - 7*24*3600

	var stats AdminDashboardStats
	err := s.conn.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM users),
			(SELECT COUNT(*) FROM users WHERE role = 'buyer'),
			(SELECT COUNT(*) FROM users WHERE role = 'seller'),
			(SELECT COUNT(*) FROM users WHERE role = 'admin'),
			(SELECT COUNT(*) FROM supplier_registrations WHERE status IN (?, ?)),
			(SELECT COUNT(*) FROM products),
			(SELECT COUNT(*) FROM orders),
			(SELECT COUNT(*) FROM buy_requests),
			(SELECT COUNT(*) FROM users WHERE created_at >= ?),
			(SELECT COUNT(*) FROM orders WHERE created_at >= ?),
			(SELECT COUNT(*) FROM buy_requests WHERE created_at >= ?)`,
		RegistrationSubmitted, RegistrationUnderReview,
		since7d, since7d, since7d,
	).Scan(
		&stats.TotalUsers,
		&stats.TotalBuyers,
		&stats.TotalSellers,
		&stats.TotalAdmins,
		&stats.PendingSupplierVerifications,
		&stats.TotalProducts,
		&stats.TotalOrders,
		&stats.TotalBuyRequests,
		&stats.RecentUsers7d,
		&stats.RecentOrders7d,
		&stats.RecentBuyRequests7d,
	)
	if err != nil {
		return AdminDashboardStats{}, fmt.Errorf("query admin dashboard stats: %w", err)
	}
	return stats, nil
}

// AdminListRegistrations returns paged supplier registration dossiers with an
// optional status filter.
func (s *Store) AdminListRegistrations(ctx context.Context, status string, limit, offset int) ([]Registration, int, error) {
	var builder queryBuilder
	if status != "" {
		builder.add("status = ?", status)
	}
	where := builder.where()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM supplier_registrations"+where, builder.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count supplier registrations: %w", err)
	}

	query := "SELECT " + registrationColumns + " FROM supplier_registrations" + where + " ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?"
	rows, err := s.conn.QueryContext(ctx, query, builder.page(limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query supplier registrations: %w", err)
	}
	defer rows.Close()

	items := make([]Registration, 0, limit)
	for rows.Next() {
		reg, err := scanRegistration(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, reg)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate supplier registrations: %w", err)
	}

	return items, total, nil
}

// AdminUpdateRegistrationStatus moves a supplier dossier to a moderation status
// (approved, rejected, suspended, under_review) and records the optional reason.
func (s *Store) AdminUpdateRegistrationStatus(ctx context.Context, id int64, status, reason string, adminID, now int64) (RegistrationDetail, error) {
	res, err := s.conn.ExecContext(ctx, `
		UPDATE supplier_registrations
		SET status = ?, status_reason = ?, reviewed_at = ?, reviewed_by = ?, updated_at = ?
		WHERE id = ?`,
		status, reason, now, adminID, now, id,
	)
	if err != nil {
		return RegistrationDetail{}, fmt.Errorf("update supplier registration %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return RegistrationDetail{}, fmt.Errorf("rows affected for registration %d: %w", id, err)
	}
	if affected == 0 {
		return RegistrationDetail{}, ErrNotFound
	}

	return s.Registration(ctx, id)
}

// AdminListUsers returns paged user accounts filtered by search term, role, or
// active status.
func (s *Store) AdminListUsers(ctx context.Context, search, role string, activeFilter *bool, limit, offset int) ([]User, int, error) {
	var builder queryBuilder
	if search != "" {
		pattern := "%" + escapeLike(strings.ToLower(search)) + "%"
		builder.add(`(LOWER(phone) LIKE ? ESCAPE '\' OR LOWER(email) LIKE ? ESCAPE '\')`, pattern, pattern)
	}
	if role != "" {
		builder.add("role = ?", role)
	}
	if activeFilter != nil {
		if *activeFilter {
			builder.add("is_active = 1")
		} else {
			builder.add("is_active = 0")
		}
	}
	where := builder.where()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM users"+where, builder.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	query := "SELECT " + userColumns + " FROM users" + where + " ORDER BY id DESC LIMIT ? OFFSET ?"
	rows, err := s.conn.QueryContext(ctx, query, builder.page(limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query users: %w", err)
	}
	defer rows.Close()

	users := make([]User, 0, limit)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate users: %w", err)
	}

	return users, total, nil
}

// AdminSetUserActive enables or disables (bans) a user account.
func (s *Store) AdminSetUserActive(ctx context.Context, userID int64, active bool) (User, error) {
	val := 0
	if active {
		val = 1
	}

	res, err := s.conn.ExecContext(ctx, `UPDATE users SET is_active = ? WHERE id = ?`, val, userID)
	if err != nil {
		return User{}, fmt.Errorf("set user %d active=%v: %w", userID, active, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return User{}, fmt.Errorf("rows affected for user %d: %w", userID, err)
	}
	if affected == 0 {
		return User{}, ErrNotFound
	}

	return s.UserByID(ctx, userID)
}

// AdminUpdateProductStatus sets a product's moderation status (pending/approved/hidden).
func (s *Store) AdminUpdateProductStatus(ctx context.Context, id int64, status string) (Product, error) {
	res, err := s.conn.ExecContext(ctx, `UPDATE products SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return Product{}, fmt.Errorf("update product %d status: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return Product{}, fmt.Errorf("rows affected for product %d: %w", id, err)
	}
	if affected == 0 {
		return Product{}, ErrNotFound
	}

	return s.Product(ctx, id)
}

// AdminDeleteProduct deletes a product from the catalogue.
func (s *Store) AdminDeleteProduct(ctx context.Context, id int64) error {
	res, err := s.conn.ExecContext(ctx, `DELETE FROM products WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete product %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected for delete product %d: %w", id, err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateCategory inserts a new marketplace category.
func (s *Store) CreateCategory(ctx context.Context, slug, title string, sortOrder int) (Category, error) {
	var existing int64
	err := s.conn.QueryRowContext(ctx, `SELECT id FROM categories WHERE slug = ?`, slug).Scan(&existing)
	if err == nil {
		return Category{}, ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Category{}, fmt.Errorf("check category slug %q: %w", slug, err)
	}

	var cat Category
	err = s.conn.QueryRowContext(ctx, `
		INSERT INTO categories (slug, title, product_count, sort_order)
		VALUES (?, ?, 0, ?)
		RETURNING id, slug, title, product_count`,
		slug, title, sortOrder,
	).Scan(&cat.ID, &cat.Slug, &cat.Title, &cat.ProductCount)
	if err != nil {
		return Category{}, fmt.Errorf("insert category %q: %w", slug, err)
	}

	return cat, nil
}

// UpdateCategory updates an existing category's mutable fields.
func (s *Store) UpdateCategory(ctx context.Context, id int64, slug, title *string, sortOrder *int) (Category, error) {
	var (
		curSlug  string
		curTitle string
		curOrder int
	)
	err := s.conn.QueryRowContext(ctx,
		`SELECT slug, title, sort_order FROM categories WHERE id = ?`, id,
	).Scan(&curSlug, &curTitle, &curOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return Category{}, ErrNotFound
	}
	if err != nil {
		return Category{}, fmt.Errorf("load category %d: %w", id, err)
	}

	if slug != nil {
		curSlug = *slug
		var conflictID int64
		err := s.conn.QueryRowContext(ctx,
			`SELECT id FROM categories WHERE slug = ? AND id <> ?`, curSlug, id,
		).Scan(&conflictID)
		if err == nil {
			return Category{}, ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Category{}, fmt.Errorf("check category slug conflict: %w", err)
		}
	}
	if title != nil {
		curTitle = *title
	}
	if sortOrder != nil {
		curOrder = *sortOrder
	}

	var updated Category
	err = s.conn.QueryRowContext(ctx, `
		UPDATE categories
		SET slug = ?, title = ?, sort_order = ?
		WHERE id = ?
		RETURNING id, slug, title, product_count`,
		curSlug, curTitle, curOrder, id,
	).Scan(&updated.ID, &updated.Slug, &updated.Title, &updated.ProductCount)
	if err != nil {
		return Category{}, fmt.Errorf("update category %d: %w", id, err)
	}

	return updated, nil
}

// DeleteCategory removes a category by id.
func (s *Store) DeleteCategory(ctx context.Context, id int64) error {
	res, err := s.conn.ExecContext(ctx, `DELETE FROM categories WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete category %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected for delete category %d: %w", id, err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// AdminListOrders returns paged orders across the whole marketplace for support
// and oversight.
func (s *Store) AdminListOrders(ctx context.Context, status, search string, from, to int64, limit, offset int) ([]Order, int, error) {
	var builder queryBuilder
	if status != "" {
		builder.add("status = ?", status)
	}
	if search != "" {
		pattern := "%" + escapeLike(search) + "%"
		builder.add(`(order_number LIKE ? ESCAPE '\' OR product_title LIKE ? ESCAPE '\' OR supplier_name LIKE ? ESCAPE '\')`,
			pattern, pattern, pattern)
	}
	if from > 0 {
		builder.add("created_at >= ?", from)
	}
	if to > 0 {
		builder.add("created_at <= ?", to)
	}
	where := builder.where()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM orders"+where, builder.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count admin orders: %w", err)
	}

	query := "SELECT " + orderColumns + " FROM orders" + where + " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"
	rows, err := s.conn.QueryContext(ctx, query, builder.page(limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query admin orders: %w", err)
	}
	defer rows.Close()

	orders := make([]Order, 0, limit)
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, 0, err
		}
		orders = append(orders, order)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate admin orders: %w", err)
	}

	return orders, total, nil
}

// AdminListBuyRequests returns paged purchase requests (RFQs) across the
// marketplace with optional status and search filters.
func (s *Store) AdminListBuyRequests(ctx context.Context, status, search string, limit, offset int) ([]BuyRequest, int, error) {
	var builder queryBuilder
	if status != "" {
		builder.add("status = ?", status)
	}
	if search != "" {
		pattern := "%" + escapeLike(search) + "%"
		builder.add(`(title LIKE ? ESCAPE '\' OR category LIKE ? ESCAPE '\' OR city LIKE ? ESCAPE '\')`,
			pattern, pattern, pattern)
	}
	where := builder.where()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM buy_requests"+where, builder.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count admin buy requests: %w", err)
	}

	query := "SELECT " + buyRequestColumns + " FROM buy_requests" + where + buyRequestOrder + " LIMIT ? OFFSET ?"
	rows, err := s.conn.QueryContext(ctx, query, builder.page(limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query admin buy requests: %w", err)
	}
	defer rows.Close()

	requests := make([]BuyRequest, 0, limit)
	for rows.Next() {
		req, err := scanBuyRequest(rows)
		if err != nil {
			return nil, 0, err
		}
		requests = append(requests, req)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate admin buy requests: %w", err)
	}

	return requests, total, nil
}
