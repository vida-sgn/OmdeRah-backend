package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Order stages of the buyer dashboard, taken from the statusType values of its
// ORDERS array: در حال تولید، بارگیری‌شده، در مسیر، تحویل‌شده.
const (
	OrderProducing = "producing"
	OrderLoaded    = "loaded"
	OrderTransit   = "transit"
	OrderDelivered = "delivered"
)

// ValidOrderStatus reports whether status is one of the four dashboard stages.
func ValidOrderStatus(status string) bool {
	switch status {
	case OrderProducing, OrderLoaded, OrderTransit, OrderDelivered:
		return true
	default:
		return false
	}
}

// Order is one purchase of a buyer.
//
// The field names follow the OrderItem type of the buyer dashboard
// (app/(dashboard)/buyer/dashboard/page.tsx): `id` becomes the unique
// order_number ("۱۴۰۵-۰۸۴۲" is stored as "1405-0842"), `image` becomes
// image_url, `quantity` becomes quantity_label, `statusType` becomes the status
// column and the matching `statusLabel` is left to the frontend. unit_price and
// total_price are integer tomans — the dashboard renders them with Persian
// digits and its own "هر کیلو …" prefix.
type Order struct {
	ID               int64  `json:"id"`
	OrderNumber      string `json:"order_number"`
	BuyerID          int64  `json:"buyer_id"`
	ProductID        *int64 `json:"product_id"`
	ProductTitle     string `json:"product_title"`
	UnitPrice        int64  `json:"unit_price"`
	ImageURL         string `json:"image_url"`
	SupplierName     string `json:"supplier_name"`
	SupplierLocation string `json:"supplier_location"`
	QuantityLabel    string `json:"quantity_label"`
	TotalPrice       int64  `json:"total_price"`
	Status           string `json:"status"`
	CreatedAt        int64  `json:"created_at"`
}

// OrderQuery holds the buyer-dashboard list filters; the handler always sets
// BuyerID, and an empty Status keeps every stage.
type OrderQuery struct {
	BuyerID int64
	Status  string
	Limit   int
	Offset  int
}

// seedOrders mirrors the ORDERS array of the buyer dashboard. The order numbers
// are the dashboard ids with Persian digits folded to ASCII, product_id points
// at the products row of the same title (every order title exists in the seeded
// catalogue) and created_at holds the Jalali date of the row as unix seconds.
var seedOrders = []Order{
	{
		ID: 1, OrderNumber: "1405-0842", ProductID: productRef(1),
		ProductTitle: "برنج طارم هاشمی درجه یک", UnitPrice: 130000,
		ImageURL:         "https://images.unsplash.com/photo-1586201375761-83865001e31c?auto=format&fit=crop&w=300&q=80",
		SupplierName:     "شالیکوبی خوشه طلایی",
		SupplierLocation: "مازندران · بابل",
		QuantityLabel:    "۱,۰۰۰ کیلوگرم", TotalPrice: 130000000,
		Status: OrderProducing, CreatedAt: seedEpoch,
	},
	{
		ID: 2, OrderNumber: "1405-0839", ProductID: productRef(7),
		ProductTitle: "پسته اکبری صادراتی", UnitPrice: 840000,
		ImageURL:         "https://images.unsplash.com/photo-1615485290382-441e4d049cb5?auto=format&fit=crop&w=300&q=80",
		SupplierName:     "خشکبار سبز کرمان",
		SupplierLocation: "کرمان",
		QuantityLabel:    "۱۰۰ کیلوگرم", TotalPrice: 84000000,
		Status: OrderLoaded, CreatedAt: seedEpoch - 24*60*60,
	},
	{
		ID: 3, OrderNumber: "1405-0833", ProductID: productRef(3),
		ProductTitle: "برنج فجر سورت‌شده", UnitPrice: 98000,
		ImageURL:         "https://images.unsplash.com/photo-1516684732162-798a0062be99?auto=format&fit=crop&w=300&q=80",
		SupplierName:     "تعاونی شالیکاران خزر",
		SupplierLocation: "مازندران · آمل",
		QuantityLabel:    "۵۰۰ کیلوگرم", TotalPrice: 49000000,
		Status: OrderTransit, CreatedAt: seedEpoch - 2*24*60*60,
	},
	{
		ID: 4, OrderNumber: "1405-0821", ProductID: productRef(2),
		ProductTitle: "برنج صدری دم‌سیاه گیلان", UnitPrice: 160000,
		ImageURL:         "https://images.unsplash.com/photo-1536304993881-ff6e9eefa2a6?auto=format&fit=crop&w=300&q=80",
		SupplierName:     "بازرگانی برنج شمال",
		SupplierLocation: "گیلان · رشت",
		QuantityLabel:    "۳۰۰ کیلوگرم", TotalPrice: 48000000,
		Status: OrderDelivered, CreatedAt: seedEpoch - 4*24*60*60,
	},
	{
		ID: 5, OrderNumber: "1405-0815", ProductID: productRef(6),
		ProductTitle: "برنج نیم‌دانه هاشمی", UnitPrice: 82000,
		ImageURL:         "https://images.unsplash.com/photo-1516684732162-798a0062be99?auto=format&fit=crop&w=300&q=80",
		SupplierName:     "عمده‌فروشی دانه سبز",
		SupplierLocation: "تهران · بازار مولوی",
		QuantityLabel:    "۲۰۰ کیلوگرم", TotalPrice: 16400000,
		Status: OrderDelivered, CreatedAt: seedEpoch - 6*24*60*60,
	},
}

// orderColumns is shared by every read so the scan order stays in sync with the
// SELECT.
const orderColumns = `id, order_number, buyer_id, product_id, product_title, unit_price,
	image_url, supplier_name, supplier_location, quantity_label, total_price, status, created_at`

// ensureOrders inserts the seed rows that are still missing.
func ensureOrders(ctx context.Context, tx *sql.Tx, buyerID int64) error {
	const insert = `
		INSERT INTO orders (id, order_number, buyer_id, product_id, product_title, unit_price,
			image_url, supplier_name, supplier_location, quantity_label, total_price, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`

	for _, order := range seedOrders {
		_, err := tx.ExecContext(ctx, insert,
			order.ID, order.OrderNumber, buyerID, order.ProductID, order.ProductTitle, order.UnitPrice,
			order.ImageURL, order.SupplierName, order.SupplierLocation, order.QuantityLabel,
			order.TotalPrice, order.Status, order.CreatedAt,
		)
		if err != nil {
			return fmt.Errorf("seed order %s: %w", order.OrderNumber, err)
		}
	}

	return nil
}

// conditions renders the WHERE clause of the buyer dashboard list.
func (q OrderQuery) conditions() (string, []any) {
	var builder queryBuilder

	builder.add("buyer_id = ?", q.BuyerID)
	if q.Status != "" {
		builder.add("status = ?", q.Status)
	}

	return builder.where(), builder.args
}

// Orders returns one page of a buyer's orders plus the unpaged total, newest
// order first like the dashboard table.
func (s *Store) Orders(ctx context.Context, q OrderQuery) ([]Order, int, error) {
	where, args := q.conditions()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM orders"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count orders: %w", err)
	}

	query := "SELECT " + orderColumns + " FROM orders" + where + " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"

	builder := queryBuilder{args: args}
	rows, err := s.conn.QueryContext(ctx, query, builder.page(q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query orders: %w", err)
	}
	defer rows.Close()

	orders := make([]Order, 0, q.Limit)
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, 0, err
		}
		orders = append(orders, order)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate orders: %w", err)
	}

	return orders, total, nil
}

// Order returns a single order, or ErrNotFound when the id is unknown.
func (s *Store) Order(ctx context.Context, id int64) (Order, error) {
	query := "SELECT " + orderColumns + " FROM orders WHERE id = ?"

	order, err := scanOrder(s.conn.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("query order %d: %w", id, err)
	}

	return order, nil
}

// scanOrder reads one row selected with orderColumns; product_id stays null
// when an order is not linked to a catalogue row.
func scanOrder(row interface{ Scan(...any) error }) (Order, error) {
	var order Order
	err := row.Scan(
		&order.ID, &order.OrderNumber, &order.BuyerID, &order.ProductID, &order.ProductTitle,
		&order.UnitPrice, &order.ImageURL, &order.SupplierName, &order.SupplierLocation,
		&order.QuantityLabel, &order.TotalPrice, &order.Status, &order.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Order{}, err
		}
		return Order{}, fmt.Errorf("scan order: %w", err)
	}

	return order, nil
}

// productRef points a seed order at the products row seeded from the same
// frontend array.
func productRef(id int64) *int64 {
	return &id
}
