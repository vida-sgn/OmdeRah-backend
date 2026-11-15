package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SellerStat is one KPI card of the seller dashboard
// (app/(dashboard)/seller/dashboard/page.tsx, the four StatCard blocks). The
// values are labels as written on that page: "۳٫۸۴", "۱۲۸,۴۵۰", "+۱۶٫۴٪". They
// are seeded verbatim and never recomputed — the figures describe Torob traffic
// and the bot negotiation history, neither of which this backend can derive
// from its own tables.
type SellerStat struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Value    string `json:"value"`
	Unit     string `json:"unit"`
	Delta    string `json:"delta"`
	Footnote string `json:"footnote"`
}

// SellerChartPoint is one hover target of the volume chart (CHART_POINTS of the
// same page): `day` is the day-of-month label, x/y are the SVG coordinates the
// page draws with, the tons and the growth are the tooltip texts.
type SellerChartPoint struct {
	Day          string `json:"day"`
	X            int    `json:"x"`
	MehrY        int    `json:"mehr_y"`
	ShahrivarY   int    `json:"shahrivar_y"`
	MehrTon      string `json:"mehr_ton"`
	ShahrivarTon string `json:"shahrivar_ton"`
	Growth       string `json:"growth"`
}

// SellerFunnelStep is one bar of the "from visit to deal" funnel (FUNNEL of the
// page): the label, its printed value and the bar width in percent.
type SellerFunnelStep struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Width int    `json:"width"`
}

// SellerCounts are the numbers the dashboard can compute from the database, as
// opposed to the seeded showcase blocks.
type SellerCounts struct {
	OpenNegotiations int `json:"open_negotiations"`
	TotalProducts    int `json:"total_products"`
	TotalOrders      int `json:"total_orders"`
}

// seedSellerStats mirrors the four StatCards of the seller dashboard, in card
// order. Key names are stable identifiers for clients; the remaining columns
// repeat the page verbatim.
var seedSellerStats = []SellerStat{
	{
		Key: "gross_sales", Label: "فروش ناخالص عمده", Value: "۳٫۸۴",
		Unit: "میلیارد تومان", Delta: "۱۶٫۴٪ افزایش", Footnote: "پیش از کسر کارمزد و مرجوعی",
	},
	{
		Key: "bot_deals", Label: "معاملات نهایی‌شده با ربات", Value: "۴۸",
		Unit: "معامله با ربات هوش مصنوعی", Delta: "۲۳٫۱٪ افزایش", Footnote: "از مجموع ۷۲ معامله",
	},
	{
		Key: "torob_views", Label: "نمایش کالا در ترب", Value: "۱۲۸,۴۵۰",
		Unit: "نمایش در مقایسه‌گر قیمت", Delta: "۱۲٫۸٪ افزایش", Footnote: "۳,۸۲۰ ورود به فروشگاه",
	},
	{
		Key: "quote_conversion", Label: "نرخ تبدیل استعلام به معامله", Value: "۸٫۴٪",
		Unit: "از استعلام‌های واجد شرایط", Delta: "۱٫۱ واحد درصد افزایش", Footnote: "۷٫۳٪ در بازه مشابه",
	},
}

// seedSellerChartPoints mirrors CHART_POINTS of the dashboard. The page lists
// them from day 1 to day 13, which is x descending (640 → 45), so the reader
// orders by x DESC to keep that array order.
var seedSellerChartPoints = []SellerChartPoint{
	{Day: "۱", X: 640, MehrY: 162, ShahrivarY: 162, MehrTon: "۲٫۱", ShahrivarTon: "۱٫۸", Growth: "+۱۶٫۶٪"},
	{Day: "۴", X: 495, MehrY: 142, ShahrivarY: 148, MehrTon: "۸٫۴", ShahrivarTon: "۷٫۲", Growth: "+۱۶٫۷٪"},
	{Day: "۷", X: 345, MehrY: 112, ShahrivarY: 122, MehrTon: "۱۲٫۱", ShahrivarTon: "۱۰٫۷", Growth: "+۱۳٫۱٪"},
	{Day: "۱۰", X: 195, MehrY: 78, ShahrivarY: 96, MehrTon: "۲۱٫۵", ShahrivarTon: "۱۸٫۴", Growth: "+۱۶٫۸٪"},
	{Day: "۱۳", X: 45, MehrY: 42, ShahrivarY: 60, MehrTon: "۲۹٫۸", ShahrivarTon: "۲۵٫۶", Growth: "+۱۶٫۴٪"},
}

// seedSellerFunnel mirrors FUNNEL of the dashboard; width descending is the
// order of the page.
var seedSellerFunnel = []SellerFunnelStep{
	{Label: "ورود از ترب", Value: "۳,۸۲۰", Width: 100},
	{Label: "استعلام واجد شرایط", Value: "۸۵۶", Width: 62},
	{Label: "معامله نهایی", Value: "۷۲", Width: 24},
}

// seedSellerRegistrationValues is the submitted supplier dossier of the seeded
// seller. The legal name, the representative and the location match the seeded
// negotiation's supplier ("شالیکوبی خوشه طلایی", "حسین رضایی", "مازندران · بابل");
// the digit fields have no counterpart in the negotiation, so they carry
// plausible seed values of the right shape.
var seedSellerRegistrationValues = struct {
	LegalName            string
	BusinessType         string
	NationalID           string
	EconomicCode         string
	ChamberRegNo         string
	ActivityField        string
	RepresentativeName   string
	RepresentativeRole   string
	RepresentativeMobile string
	Landline             string
	OwnerName            string
	OwnerNationalCode    string
	Province             string
	City                 string
	Address              string
	WarehouseName        string
	PostalCode           string
	Latitude             float64
	Longitude            float64
}{
	LegalName:            "شالیکوبی خوشه طلایی",
	BusinessType:         "شرکت با مسئولیت محدود",
	NationalID:           "14009876543",
	EconomicCode:         "411234567890",
	ChamberRegNo:         "123456",
	ActivityField:        "عمده‌فروشی مواد غذایی و برنج",
	RepresentativeName:   "حسین رضایی",
	RepresentativeRole:   "مدیر فروش",
	RepresentativeMobile: "09121111111",
	Landline:             "01132456789",
	OwnerName:            "حسین رضایی",
	OwnerNationalCode:    "0079123456",
	Province:             "مازندران",
	City:                 "بابل",
	Address:              "مازندران، بابل، کیلومتر ۵ جاده آمل، انبار شالیکوبی خوشه طلایی",
	WarehouseName:        "انبار مرکزی شالیکوبی خوشه طلایی",
	PostalCode:           "4713812345",
	Latitude:             36.5513,
	Longitude:            52.6789,
}

// ensureSellerDashboard inserts the showcase rows that are still missing.
func ensureSellerDashboard(ctx context.Context, tx *sql.Tx) error {
	const insertStat = `
		INSERT INTO seller_stats (key, label, value, unit, delta, footnote)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (key) DO NOTHING`

	for _, stat := range seedSellerStats {
		_, err := tx.ExecContext(ctx, insertStat,
			stat.Key, stat.Label, stat.Value, stat.Unit, stat.Delta, stat.Footnote,
		)
		if err != nil {
			return fmt.Errorf("seed seller stat %q: %w", stat.Key, err)
		}
	}

	const insertPoint = `
		INSERT INTO seller_chart_points (day, x, mehr_y, shahrivar_y, mehr_ton, shahrivar_ton, growth)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (day) DO NOTHING`

	for _, point := range seedSellerChartPoints {
		_, err := tx.ExecContext(ctx, insertPoint,
			point.Day, point.X, point.MehrY, point.ShahrivarY,
			point.MehrTon, point.ShahrivarTon, point.Growth,
		)
		if err != nil {
			return fmt.Errorf("seed seller chart point %q: %w", point.Day, err)
		}
	}

	const insertStep = `
		INSERT INTO seller_funnel (label, value, width)
		VALUES (?, ?, ?)
		ON CONFLICT (label) DO NOTHING`

	for _, step := range seedSellerFunnel {
		_, err := tx.ExecContext(ctx, insertStep, step.Label, step.Value, step.Width)
		if err != nil {
			return fmt.Errorf("seed seller funnel step %q: %w", step.Label, err)
		}
	}

	return nil
}

// ensureSeedSellerRegistration gives the seeded seller a submitted supplier
// dossier, so POST /api/seller/products works for it without walking the
// wizard. An account that already owns a dossier keeps it untouched.
func ensureSeedSellerRegistration(ctx context.Context, tx *sql.Tx, sellerID int64) error {
	values := seedSellerRegistrationValues

	const insert = `
		INSERT INTO supplier_registrations (user_id, status,
			legal_name, business_type, national_id, economic_code, chamber_reg_no,
			activity_field, representative_name, representative_role, representative_mobile, landline,
			owner_name, owner_national_code,
			province, city, address, warehouse_name, postal_code, warehouse_lat, warehouse_lng,
			submitted_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO NOTHING`

	_, err := tx.ExecContext(ctx, insert,
		sellerID, RegistrationSubmitted,
		values.LegalName, values.BusinessType, values.NationalID, values.EconomicCode, values.ChamberRegNo,
		values.ActivityField, values.RepresentativeName, values.RepresentativeRole,
		values.RepresentativeMobile, values.Landline,
		values.OwnerName, values.OwnerNationalCode,
		values.Province, values.City, values.Address, values.WarehouseName, values.PostalCode,
		values.Latitude, values.Longitude,
		seedEpoch, seedEpoch, seedEpoch,
	)
	if err != nil {
		return fmt.Errorf("seed supplier registration of seller %d: %w", sellerID, err)
	}

	// The row id is only known after the insert, so the reference of the seeded
	// dossier is stamped by the database itself.
	if _, err := tx.ExecContext(ctx,
		`UPDATE supplier_registrations SET tracking_code = `+trackingCodeSQL+
			` WHERE user_id = ? AND tracking_code = ''`, sellerID,
	); err != nil {
		return fmt.Errorf("stamp tracking code of seller %d: %w", sellerID, err)
	}

	return nil
}

// SellerStats returns the seeded KPI cards in card order. The table has no sort
// column (the page order is the seed order), so the insert order is kept.
func (s *Store) SellerStats(ctx context.Context) ([]SellerStat, error) {
	const query = `
		SELECT key, label, value, unit, delta, footnote
		FROM seller_stats
		ORDER BY rowid`

	rows, err := s.conn.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query seller stats: %w", err)
	}
	defer rows.Close()

	stats := make([]SellerStat, 0, 4)
	for rows.Next() {
		var stat SellerStat
		err := rows.Scan(&stat.Key, &stat.Label, &stat.Value, &stat.Unit, &stat.Delta, &stat.Footnote)
		if err != nil {
			return nil, fmt.Errorf("scan seller stat: %w", err)
		}
		stats = append(stats, stat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate seller stats: %w", err)
	}

	return stats, nil
}

// SellerChartPoints returns the chart hover targets in page order (day 1 to
// day 13), which is x descending.
func (s *Store) SellerChartPoints(ctx context.Context) ([]SellerChartPoint, error) {
	const query = `
		SELECT day, x, mehr_y, shahrivar_y, mehr_ton, shahrivar_ton, growth
		FROM seller_chart_points
		ORDER BY x DESC`

	rows, err := s.conn.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query seller chart points: %w", err)
	}
	defer rows.Close()

	points := make([]SellerChartPoint, 0, 5)
	for rows.Next() {
		var point SellerChartPoint
		err := rows.Scan(
			&point.Day, &point.X, &point.MehrY, &point.ShahrivarY,
			&point.MehrTon, &point.ShahrivarTon, &point.Growth,
		)
		if err != nil {
			return nil, fmt.Errorf("scan seller chart point: %w", err)
		}
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate seller chart points: %w", err)
	}

	return points, nil
}

// SellerFunnel returns the funnel steps in page order, which is width
// descending.
func (s *Store) SellerFunnel(ctx context.Context) ([]SellerFunnelStep, error) {
	const query = `
		SELECT label, value, width
		FROM seller_funnel
		ORDER BY width DESC`

	rows, err := s.conn.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query seller funnel: %w", err)
	}
	defer rows.Close()

	steps := make([]SellerFunnelStep, 0, 3)
	for rows.Next() {
		var step SellerFunnelStep
		if err := rows.Scan(&step.Label, &step.Value, &step.Width); err != nil {
			return nil, fmt.Errorf("scan seller funnel step: %w", err)
		}
		steps = append(steps, step)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate seller funnel: %w", err)
	}

	return steps, nil
}

// SellerCounts computes the live numbers of the seller dashboard: its open
// negotiations, the products it published and the orders of its legal entity.
// Orders carry the supplier name denormalised, so they are matched on the
// legal name of the seller's dossier; an account without a registration has no
// supplier name and therefore no orders.
func (s *Store) SellerCounts(ctx context.Context, sellerID int64) (SellerCounts, error) {
	var counts SellerCounts

	const openNegotiations = `SELECT COUNT(*) FROM negotiations WHERE seller_id = ? AND status = ?`
	if err := s.conn.QueryRowContext(ctx, openNegotiations, sellerID, NegotiationNegotiating).
		Scan(&counts.OpenNegotiations); err != nil {
		return SellerCounts{}, fmt.Errorf("count open negotiations of seller %d: %w", sellerID, err)
	}

	const publishedProducts = `SELECT COUNT(*) FROM products WHERE created_by = ?`
	if err := s.conn.QueryRowContext(ctx, publishedProducts, sellerID).
		Scan(&counts.TotalProducts); err != nil {
		return SellerCounts{}, fmt.Errorf("count products of seller %d: %w", sellerID, err)
	}

	registration, err := s.registrationByUser(ctx, sellerID)
	if errors.Is(err, ErrNotFound) {
		return counts, nil
	}
	if err != nil {
		return SellerCounts{}, err
	}

	const supplierOrders = `SELECT COUNT(*) FROM orders WHERE supplier_name = ?`
	if err := s.conn.QueryRowContext(ctx, supplierOrders, registration.LegalName).
		Scan(&counts.TotalOrders); err != nil {
		return SellerCounts{}, fmt.Errorf("count orders of supplier %q: %w", registration.LegalName, err)
	}

	return counts, nil
}
