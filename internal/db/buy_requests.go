package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Buy request statuses: mirroring the BuyRequest type of the home page
// (app/(main)/page.tsx), the label follows is_urgent — an urgent demand is
// "خرید فوری", every other one waits for offers.
const (
	BuyRequestStatusUrgent    = "خرید فوری"
	BuyRequestStatusReceiving = "در حال دریافت پیشنهاد"
)

// seedBuyerPhone is the development buyer that owns the seeded buy requests and
// orders. Logging in with 09120000000 reaches that account, so the seeded
// dashboard rows are visible without posting data first.
const seedBuyerPhone = "9120000000"

// BuyRequest is one wholesale demand published by a buyer.
//
// The field names follow the BuyRequest type of app/(main)/page.tsx: the
// frontend's `amount` is stored as amount_label, `isUrgent` as is_urgent and
// its "۱۲ پیشنهاد" label becomes the numeric offers_count. `time` is a relative
// display label and is replaced by created_at (unix seconds).
type BuyRequest struct {
	ID          int64  `json:"id"`
	BuyerID     int64  `json:"buyer_id"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	AmountLabel string `json:"amount_label"`
	City        string `json:"city"`
	Status      string `json:"status"`
	IsUrgent    bool   `json:"is_urgent"`
	OffersCount int64  `json:"offers_count"`
	CreatedAt   int64  `json:"created_at"`
}

// BuyRequestFields are the writable columns of a new request. The status and
// the offer count are derived by CreateBuyRequest, never taken from a client.
type BuyRequestFields struct {
	Title       string
	Category    string
	AmountLabel string
	City        string
	IsUrgent    bool
}

// seedBuyRequests mirrors the BUY_REQUESTS array of the home page. created_at
// is seedEpoch minus the offset of the relative label the frontend shows
// ("۳۰ دقیقه پیش" …), so the list keeps its newest-first order.
var seedBuyRequests = []BuyRequest{
	{
		ID: 1, Title: "خرید عمده برنج طارم ایرانی",
		Category:    "کشاورزی و غذایی · خریدار تأییدشده",
		AmountLabel: "۵ تن", City: "مشهد",
		Status: BuyRequestStatusUrgent, IsUrgent: true, OffersCount: 12,
		CreatedAt: seedEpoch - 30*60,
	},
	{
		ID: 2, Title: "خرید ورق فولادی گالوانیزه",
		Category:    "مواد اولیه · خریدار تأییدشده",
		AmountLabel: "۲۰ تن", City: "تهران",
		Status: BuyRequestStatusReceiving, IsUrgent: false, OffersCount: 8,
		CreatedAt: seedEpoch - 60*60,
	},
	{
		ID: 3, Title: "خرید کارتن پنج‌لایه صادراتی",
		Category:    "بسته‌بندی · خریدار تأییدشده",
		AmountLabel: "۱۰,۰۰۰ عدد", City: "اصفهان",
		Status: BuyRequestStatusReceiving, IsUrgent: false, OffersCount: 6,
		CreatedAt: seedEpoch - 3*60*60,
	},
}

// buyRequestColumns is shared by every read so the scan order stays in sync
// with the SELECT.
const buyRequestColumns = `id, buyer_id, title, category, amount_label, city, status,
	is_urgent, offers_count, created_at`

// buyRequestOrder keeps the newest demand first, like the home page list.
const buyRequestOrder = ` ORDER BY created_at DESC, id DESC`

// ensureSeedBuyer creates the seeded dev buyer on first start and returns its
// id, so the seeded requests and orders always have an owner.
func ensureSeedBuyer(ctx context.Context, tx *sql.Tx) (int64, error) {
	const insert = `
		INSERT INTO users (phone, role, created_at)
		VALUES (?, 'buyer', ?)
		ON CONFLICT (phone) DO NOTHING`

	if _, err := tx.ExecContext(ctx, insert, seedBuyerPhone, seedEpoch); err != nil {
		return 0, fmt.Errorf("seed buyer %q: %w", seedBuyerPhone, err)
	}

	const query = `SELECT id FROM users WHERE phone = ?`

	var id int64
	if err := tx.QueryRowContext(ctx, query, seedBuyerPhone).Scan(&id); err != nil {
		return 0, fmt.Errorf("load seed buyer %q: %w", seedBuyerPhone, err)
	}

	return id, nil
}

// ensureBuyRequests inserts the seed rows that are still missing.
func ensureBuyRequests(ctx context.Context, tx *sql.Tx, buyerID int64) error {
	const insert = `
		INSERT INTO buy_requests (id, buyer_id, title, category, amount_label, city,
			status, is_urgent, offers_count, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`

	for _, request := range seedBuyRequests {
		_, err := tx.ExecContext(ctx, insert,
			request.ID, buyerID, request.Title, request.Category, request.AmountLabel, request.City,
			request.Status, request.IsUrgent, request.OffersCount, request.CreatedAt,
		)
		if err != nil {
			return fmt.Errorf("seed buy request %d: %w", request.ID, err)
		}
	}

	return nil
}

// BuyRequests returns one page of every request plus the unpaged total; this
// backs the public list of the home page.
func (s *Store) BuyRequests(ctx context.Context, limit, offset int) ([]BuyRequest, int, error) {
	return s.listBuyRequests(ctx, "", nil, limit, offset)
}

// BuyRequestsByBuyer returns one page of the requests of one buyer.
func (s *Store) BuyRequestsByBuyer(ctx context.Context, buyerID int64, limit, offset int) ([]BuyRequest, int, error) {
	return s.listBuyRequests(ctx, " WHERE buyer_id = ?", []any{buyerID}, limit, offset)
}

// listBuyRequests counts and reads one page of the rows matching where.
func (s *Store) listBuyRequests(ctx context.Context, where string, args []any, limit, offset int) ([]BuyRequest, int, error) {
	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM buy_requests"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count buy requests: %w", err)
	}

	query := "SELECT " + buyRequestColumns + " FROM buy_requests" + where + buyRequestOrder + " LIMIT ? OFFSET ?"

	builder := queryBuilder{args: args}
	rows, err := s.conn.QueryContext(ctx, query, builder.page(limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query buy requests: %w", err)
	}
	defer rows.Close()

	requests := make([]BuyRequest, 0, limit)
	for rows.Next() {
		request, err := scanBuyRequest(rows)
		if err != nil {
			return nil, 0, err
		}
		requests = append(requests, request)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate buy requests: %w", err)
	}

	return requests, total, nil
}

// BuyRequest returns a single request, or ErrNotFound when the id is unknown.
func (s *Store) BuyRequest(ctx context.Context, id int64) (BuyRequest, error) {
	query := "SELECT " + buyRequestColumns + " FROM buy_requests WHERE id = ?"

	request, err := scanBuyRequest(s.conn.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return BuyRequest{}, ErrNotFound
	}
	if err != nil {
		return BuyRequest{}, fmt.Errorf("query buy request %d: %w", id, err)
	}

	return request, nil
}

// CreateBuyRequest inserts a request of one buyer and returns the stored row.
// A new request starts without offers, and its status label is derived from
// is_urgent so the pair can never disagree.
func (s *Store) CreateBuyRequest(ctx context.Context, buyerID int64, fields BuyRequestFields, now int64) (BuyRequest, error) {
	const insert = `
		INSERT INTO buy_requests (buyer_id, title, category, amount_label, city,
			status, is_urgent, offers_count, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?)
		RETURNING id`

	var id int64
	err := s.conn.QueryRowContext(ctx, insert,
		buyerID, fields.Title, fields.Category, fields.AmountLabel, fields.City,
		buyRequestStatus(fields.IsUrgent), fields.IsUrgent, now,
	).Scan(&id)
	if err != nil {
		return BuyRequest{}, fmt.Errorf("insert buy request: %w", err)
	}

	return s.BuyRequest(ctx, id)
}

// buyRequestStatus derives the label the frontend pairs with is_urgent.
func buyRequestStatus(urgent bool) string {
	if urgent {
		return BuyRequestStatusUrgent
	}

	return BuyRequestStatusReceiving
}

// scanBuyRequest reads one row selected with buyRequestColumns.
func scanBuyRequest(row interface{ Scan(...any) error }) (BuyRequest, error) {
	var request BuyRequest
	err := row.Scan(
		&request.ID, &request.BuyerID, &request.Title, &request.Category, &request.AmountLabel,
		&request.City, &request.Status, &request.IsUrgent, &request.OffersCount, &request.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BuyRequest{}, err
		}
		return BuyRequest{}, fmt.Errorf("scan buy request: %w", err)
	}

	return request, nil
}
