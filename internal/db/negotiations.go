package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Negotiation statuses, taken from the statusType values of the NegotiationItem
// type in components/InvoicePreviewModal.tsx: negotiating, agreed, expired.
const (
	NegotiationNegotiating = "negotiating"
	NegotiationAgreed      = "agreed"
	NegotiationExpired     = "expired"
)

// Status labels of the negotiations page. The first two are the labels of its
// seeded rows, the third is the row that waits for the seller to answer;
// NegotiationLabelAgreed is the label the page shows once a deal is agreed.
const (
	NegotiationLabelNegotiating   = "در حال مذاکره"
	NegotiationLabelAwaitingReply = "در انتظار پاسخ فروشنده"
	NegotiationLabelAgreed        = "توافق‌شده · آماده پیش‌فاکتور"
)

// The two sides of a thread and the roles of MessageBubble's `from` prop.
const (
	NegotiationPartyBuyer  = "buyer"
	NegotiationPartySeller = "seller"
)

// Proposal statuses of the direct-offer card of the chat page.
const (
	ProposalPending  = "pending"
	ProposalAccepted = "accepted"
	ProposalRejected = "rejected"
)

// The two tabs of the negotiations page (categoryGroup of NegotiationItem).
const (
	CategoryGroupActive   = "active"
	CategoryGroupArchived = "archived"
)

// Errors of the proposal accepts: a proposal that is already settled and one
// the buyer offered itself can not be accepted.
var (
	ErrProposalNotPending = errors.New("proposal is not pending")
	ErrNotSellerProposal  = errors.New("proposal was not offered by the seller")
)

// seedSellerPhone is the development seller that holds the seller side of the
// seeded negotiations. Logging in with 09121111111 reaches that account, so the
// seller routes return the same threads the buyer routes do.
const seedSellerPhone = "9121111111"

// negotiationCodePrefix and negotiationCodeWidth describe the seeded codes
// ("NEGO-1405-01"); a thread created through POST /api/buyer/negotiations
// continues that sequence ("NEGO-1405-04").
const (
	negotiationCodePrefix = "NEGO-1405-"
	negotiationCodeWidth  = 2
)

// invoiceCodePrefix and invoiceCodeWidth describe the seeded invoice codes
// ("INV-1405-8821"); a new thread continues the sequence with the highest
// stored suffix plus one ("INV-1405-8822"), like the order numbers.
const (
	invoiceCodePrefix = "INV-1405-"
	invoiceCodeWidth  = 4
)

// Negotiation is one deal thread.
//
// The field names follow the NegotiationItem type of
// components/InvoicePreviewModal.tsx (the type the negotiations page imports),
// with its `categoryGroup` derived from is_archived: the page only branches on
// "active" and "archived". `title`/`supplier` become product_title/supplier_name
// and `lastOffer`/`basePrice`/`unitWeight` become last_offer_price/base_price/
// unit_weight_label; the money fields are integer tomans and the labels the page
// prints in Persian digits are left to the frontend. Like the orders, the
// relative `timeText` label is replaced by created_at (unix seconds).
type Negotiation struct {
	ID              int64  `json:"id"`
	Code            string `json:"code"`
	InvoiceCode     string `json:"invoice_code"`
	CategoryGroup   string `json:"category_group"`
	BuyerID         int64  `json:"buyer_id"`
	SellerID        *int64 `json:"seller_id"`
	ProductID       *int64 `json:"product_id"`
	ProductTitle    string `json:"product_title"`
	SupplierName    string `json:"supplier_name"`
	RepName         string `json:"rep_name"`
	Location        string `json:"location"`
	BasePrice       int64  `json:"base_price"`
	LastOfferPrice  int64  `json:"last_offer_price"`
	UnitWeightLabel string `json:"unit_weight_label"`
	BagsText        string `json:"bags_text"`
	Status          string `json:"status"`
	StatusLabel     string `json:"status_label"`
	DiscountPercent string `json:"discount_percent"`
	SavingsAmount   int64  `json:"savings_amount"`
	GoodsTotal      int64  `json:"goods_total"`
	ShippingCost    int64  `json:"shipping_cost"`
	FinalAmount     int64  `json:"final_amount"`
	ImageURL        string `json:"image_url"`
	IsArchived      bool   `json:"is_archived"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// NegotiationMessage is one bubble of a thread: `from`/`author` of
// components/chat/MessageBubble.tsx become sender_role/sender_name and `time`
// becomes created_at.
type NegotiationMessage struct {
	ID            int64  `json:"id"`
	NegotiationID int64  `json:"negotiation_id"`
	SenderRole    string `json:"sender_role"`
	SenderName    string `json:"sender_name"`
	Body          string `json:"body"`
	CreatedAt     int64  `json:"created_at"`
}

// NegotiationProposal is one direct price offer of either party: the unitPrice
// and volume of components/chat/ProposalCard.tsx become price (integer tomans
// per kilo) and quantity_label.
type NegotiationProposal struct {
	ID            int64  `json:"id"`
	NegotiationID int64  `json:"negotiation_id"`
	OfferedBy     string `json:"offered_by"`
	Price         int64  `json:"price"`
	QuantityLabel string `json:"quantity_label"`
	Status        string `json:"status"`
	CreatedAt     int64  `json:"created_at"`
}

// NegotiationInvoice carries exactly the fields components/InvoicePreviewModal.tsx
// reads from its `item`; every amount is copied from the stored negotiation, so
// the preview never recomputes a price.
type NegotiationInvoice struct {
	NegotiationID   int64  `json:"negotiation_id"`
	InvoiceCode     string `json:"invoice_code"`
	Code            string `json:"code"`
	Title           string `json:"title"`
	Supplier        string `json:"supplier"`
	RepName         string `json:"rep_name"`
	Location        string `json:"location"`
	UnitWeight      string `json:"unit_weight"`
	BagsText        string `json:"bags_text"`
	LastOffer       int64  `json:"last_offer"`
	BasePrice       int64  `json:"base_price"`
	DiscountPercent string `json:"discount_percent"`
	SavingsAmount   int64  `json:"savings_amount"`
	GoodsTotal      int64  `json:"goods_total"`
	ShippingCost    int64  `json:"shipping_cost"`
	FinalAmount     int64  `json:"final_amount"`
	Status          string `json:"status"`
	StatusLabel     string `json:"status_label"`
	IssuedAt        int64  `json:"issued_at"`
}

// NegotiationDetail is one thread with its chat, its offers, its invoice
// preview and — once the buyer placed one — the order that came out of the
// agreed deal.
type NegotiationDetail struct {
	Negotiation
	Messages  []NegotiationMessage  `json:"messages"`
	Proposals []NegotiationProposal `json:"proposals"`
	Invoice   NegotiationInvoice    `json:"invoice"`
	Order     *Order                `json:"order"`
}

// NewNegotiation is one thread a buyer opens from a catalogue product through
// POST /api/buyer/negotiations. A product only carries its supplier's name, so
// the handler resolves the seller account behind that name first and passes its
// id here: the thread belongs to that seller's dashboard from its first message.
// The amounts start at the product's base price and no total is computed,
// because nothing was negotiated yet.
type NewNegotiation struct {
	BuyerID         int64
	SellerID        int64
	ProductID       int64
	ProductTitle    string
	SupplierName    string
	Location        string
	BasePrice       int64
	UnitWeightLabel string
	ImageURL        string
	CreatedAt       int64
}

// NegotiationQuery holds the list filters. Exactly one of BuyerID and SellerID
// is set by the handlers: the buyer dashboard reads its own threads and the
// seller dashboard the threads of the same seller. An empty Tab keeps both page
// tabs, and Search matches title, supplier or code like the page filter.
type NegotiationQuery struct {
	BuyerID  int64
	SellerID int64
	Tab      string
	Search   string
	Limit    int
	Offset   int
}

// Invoice projects the stored money fields onto the invoice preview object.
func (n Negotiation) Invoice() NegotiationInvoice {
	return NegotiationInvoice{
		NegotiationID:   n.ID,
		InvoiceCode:     n.InvoiceCode,
		Code:            n.Code,
		Title:           n.ProductTitle,
		Supplier:        n.SupplierName,
		RepName:         n.RepName,
		Location:        n.Location,
		UnitWeight:      n.UnitWeightLabel,
		BagsText:        n.BagsText,
		LastOffer:       n.LastOfferPrice,
		BasePrice:       n.BasePrice,
		DiscountPercent: n.DiscountPercent,
		SavingsAmount:   n.SavingsAmount,
		GoodsTotal:      n.GoodsTotal,
		ShippingCost:    n.ShippingCost,
		FinalAmount:     n.FinalAmount,
		Status:          n.Status,
		StatusLabel:     n.StatusLabel,
		IssuedAt:        n.CreatedAt,
	}
}

// ValidNegotiationTab reports whether tab is one of the two page tabs; the
// empty string means "both".
func ValidNegotiationTab(tab string) bool {
	switch tab {
	case "", CategoryGroupActive, CategoryGroupArchived:
		return true
	default:
		return false
	}
}

// seedNegotiation is one seeded thread: the row, its chat and its single
// proposal.
type seedNegotiation struct {
	negotiation Negotiation
	messages    []seedNegotiationMessage
	proposal    *seedNegotiationProposal
}

type seedNegotiationMessage struct {
	id        int64
	role      string
	name      string
	body      string
	createdAt int64
}

type seedNegotiationProposal struct {
	id            int64
	offeredBy     string
	price         int64
	quantityLabel string
	status        string
	createdAt     int64
}

// seedNegotiations mirrors the NEGOTIATIONS array of the negotiations page.
// The chat example of app/(main)/chat/page.tsx supplies the two messages and
// the offer of the first thread; the other two start with the opening message
// of the buyer. created_at is seedEpoch minus the offset of the relative label
// the page prints ("۱۰ دقیقه پیش" …), so the list keeps its order, and the
// proposals repeat the stored last_offer_price instead of a new price.
var seedNegotiations = []seedNegotiation{
	{
		negotiation: Negotiation{
			ID: 1, Code: "NEGO-1405-01", InvoiceCode: "INV-1405-8821",
			ProductID: productRef(1), ProductTitle: "برنج طارم هاشمی درجه یک",
			SupplierName: "شالیکوبی خوشه طلایی", RepName: "حسین رضایی",
			Location:  "مازندران · بابل",
			BasePrice: 130000, LastOfferPrice: 126000,
			UnitWeightLabel: "۵,۰۰۰ کیلوگرم", BagsText: "۵۰۰ کیسه ۱۰ کیلوگرمی",
			Status: NegotiationNegotiating, StatusLabel: NegotiationLabelNegotiating,
			DiscountPercent: "۳٪", SavingsAmount: 20000000,
			GoodsTotal: 630000000, ShippingCost: 3000000, FinalAmount: 633000000,
			ImageURL:  "https://images.unsplash.com/photo-1586201375761-83865001e31c?auto=format&fit=crop&w=300&q=80",
			CreatedAt: seedEpoch - 10*60, UpdatedAt: seedEpoch - 9*60,
		},
		messages: []seedNegotiationMessage{
			{
				id: 1, role: NegotiationPartyBuyer, name: "خریدار",
				body:      "برای ۵ تن برنج، قیمت هر کیلو ۱۲۶,۰۰۰ تومان و تحویل تهران در ۲ روز امکان دارد؟",
				createdAt: seedEpoch - 10*60,
			},
			{
				id: 2, role: NegotiationPartySeller, name: "حسین رضایی · شالیکوبی خوشه طلایی",
				body:      "سلام! موجودی ۲۰ تن آماده داریم. قیمت ۱۲۶,۰۰۰ تومان برای شما ممکنه. عکس انبار رو برای اطمینان فرستادم.",
				createdAt: seedEpoch - 9*60,
			},
		},
		proposal: &seedNegotiationProposal{
			id: 1, offeredBy: NegotiationPartySeller, price: 126000,
			quantityLabel: "۵,۰۰۰ کیلوگرم", status: ProposalPending,
			createdAt: seedEpoch - 9*60,
		},
	},
	{
		negotiation: Negotiation{
			ID: 2, Code: "NEGO-1405-02", InvoiceCode: "INV-1405-8815",
			ProductID: productRef(7), ProductTitle: "پسته اکبری صادراتی",
			SupplierName: "خشکبار سبز کرمان", RepName: "رضا کریمی",
			Location:  "کرمان",
			BasePrice: 840000, LastOfferPrice: 820000,
			UnitWeightLabel: "۱۰۰ کیلوگرم", BagsText: "۱۰ کیسه ۱۰ کیلوگرمی",
			Status: NegotiationAgreed, StatusLabel: NegotiationLabelAgreed,
			DiscountPercent: "۲.۳٪", SavingsAmount: 2000000,
			GoodsTotal: 82000000, ShippingCost: 2000000, FinalAmount: 84000000,
			ImageURL:  "https://images.unsplash.com/photo-1615485290382-441e4d049cb5?auto=format&fit=crop&w=300&q=80",
			CreatedAt: seedEpoch - 2*60*60, UpdatedAt: seedEpoch - 2*60*60,
		},
		messages: []seedNegotiationMessage{
			{
				id: 3, role: NegotiationPartyBuyer, name: "خریدار",
				body:      "برای ۱۰۰ کیلوگرم پسته اکبری، قیمت هر کیلو ۸۲۰,۰۰۰ تومان و بسته‌بندی صادراتی ممکن است؟",
				createdAt: seedEpoch - 2*60*60,
			},
			{
				id: 4, role: NegotiationPartySeller, name: "رضا کریمی · خشکبار سبز کرمان",
				body:      "با ۸۲۰,۰۰۰ تومان هر کیلو و بسته‌بندی صادراتی موافقیم؛ پیش‌فاکتور را از همین پرونده صادر کنید.",
				createdAt: seedEpoch - 2*60*60 + 60,
			},
		},
		proposal: &seedNegotiationProposal{
			id: 2, offeredBy: NegotiationPartySeller, price: 820000,
			quantityLabel: "۱۰۰ کیلوگرم", status: ProposalAccepted,
			createdAt: seedEpoch - 2*60*60 + 60,
		},
	},
	{
		negotiation: Negotiation{
			ID: 3, Code: "NEGO-1405-03", InvoiceCode: "INV-1405-8790",
			ProductID: productRef(3), ProductTitle: "برنج فجر سورت‌شده",
			SupplierName: "تعاونی شالیکاران خزر", RepName: "محسن صادقی",
			Location:  "مازندران · آمل",
			BasePrice: 98000, LastOfferPrice: 95000,
			UnitWeightLabel: "۵۰۰ کیلوگرم", BagsText: "۵۰ کیسه ۱۰ کیلوگرمی",
			Status: NegotiationNegotiating, StatusLabel: NegotiationLabelAwaitingReply,
			DiscountPercent: "۳٪", SavingsAmount: 1500000,
			GoodsTotal: 47500000, ShippingCost: 1500000, FinalAmount: 49000000,
			ImageURL:  "https://images.unsplash.com/photo-1516684732162-798a0062be99?auto=format&fit=crop&w=300&q=80",
			CreatedAt: seedEpoch - 24*60*60, UpdatedAt: seedEpoch - 24*60*60 + 60,
		},
		messages: []seedNegotiationMessage{
			{
				id: 5, role: NegotiationPartyBuyer, name: "خریدار",
				body:      "برای ۵۰۰ کیلوگرم برنج فجر، هر کیلو ۹۵,۰۰۰ تومان پیشنهاد می‌دهیم؛ امکان تأیید دارید؟",
				createdAt: seedEpoch - 24*60*60,
			},
		},
		proposal: &seedNegotiationProposal{
			id: 3, offeredBy: NegotiationPartyBuyer, price: 95000,
			quantityLabel: "۵۰۰ کیلوگرم", status: ProposalPending,
			createdAt: seedEpoch - 24*60*60 + 60,
		},
	},
}

// negotiationColumns is shared by every read so the scan order stays in sync
// with the SELECT.
const negotiationColumns = `id, code, invoice_code, buyer_id, seller_id, product_id,
	product_title, supplier_name, rep_name, location, base_price, last_offer_price,
	unit_weight_label, bags_text, status, status_label, discount_percent, savings_amount,
	goods_total, shipping_cost, final_amount, image_url, is_archived, created_at, updated_at`

// negotiationMessageColumns and negotiationProposalColumns follow the same
// rule for the two child tables.
const negotiationMessageColumns = `id, negotiation_id, sender_role, sender_name, body, created_at`

const negotiationProposalColumns = `id, negotiation_id, offered_by, price, quantity_label, status, created_at`

// ensureSeedSeller creates the seeded dev seller on first start and returns its
// id, so the seeded negotiations always have a seller side.
func ensureSeedSeller(ctx context.Context, tx *sql.Tx) (int64, error) {
	const insert = `
		INSERT INTO users (phone, role, created_at)
		VALUES (?, 'seller', ?)
		ON CONFLICT (phone) DO NOTHING`

	if _, err := tx.ExecContext(ctx, insert, seedSellerPhone, seedEpoch); err != nil {
		return 0, fmt.Errorf("seed seller %q: %w", seedSellerPhone, err)
	}

	const query = `SELECT id FROM users WHERE phone = ?`

	var id int64
	if err := tx.QueryRowContext(ctx, query, seedSellerPhone).Scan(&id); err != nil {
		return 0, fmt.Errorf("load seed seller %q: %w", seedSellerPhone, err)
	}

	return id, nil
}

// ensureNegotiations inserts the seed rows that are still missing.
func ensureNegotiations(ctx context.Context, tx *sql.Tx, buyerID, sellerID int64) error {
	const insertNegotiation = `
		INSERT INTO negotiations (id, code, invoice_code, buyer_id, seller_id, product_id,
			product_title, supplier_name, rep_name, location, base_price, last_offer_price,
			unit_weight_label, bags_text, status, status_label, discount_percent, savings_amount,
			goods_total, shipping_cost, final_amount, image_url, is_archived, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT (id) DO NOTHING`

	const insertMessage = `
		INSERT INTO negotiation_messages (id, negotiation_id, sender_role, sender_name, body, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`

	const insertProposal = `
		INSERT INTO negotiation_proposals (id, negotiation_id, offered_by, price, quantity_label, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`

	for _, seed := range seedNegotiations {
		negotiation := seed.negotiation

		_, err := tx.ExecContext(ctx, insertNegotiation,
			negotiation.ID, negotiation.Code, negotiation.InvoiceCode, buyerID, sellerID,
			negotiation.ProductID, negotiation.ProductTitle, negotiation.SupplierName,
			negotiation.RepName, negotiation.Location, negotiation.BasePrice,
			negotiation.LastOfferPrice, negotiation.UnitWeightLabel, negotiation.BagsText,
			negotiation.Status, negotiation.StatusLabel, negotiation.DiscountPercent,
			negotiation.SavingsAmount, negotiation.GoodsTotal, negotiation.ShippingCost,
			negotiation.FinalAmount, negotiation.ImageURL, negotiation.CreatedAt, negotiation.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("seed negotiation %s: %w", negotiation.Code, err)
		}

		for _, message := range seed.messages {
			_, err := tx.ExecContext(ctx, insertMessage,
				message.id, negotiation.ID, message.role, message.name, message.body, message.createdAt,
			)
			if err != nil {
				return fmt.Errorf("seed message %d of negotiation %s: %w", message.id, negotiation.Code, err)
			}
		}

		if seed.proposal != nil {
			proposal := seed.proposal
			_, err := tx.ExecContext(ctx, insertProposal,
				proposal.id, negotiation.ID, proposal.offeredBy, proposal.price,
				proposal.quantityLabel, proposal.status, proposal.createdAt,
			)
			if err != nil {
				return fmt.Errorf("seed proposal %d of negotiation %s: %w", proposal.id, negotiation.Code, err)
			}
		}
	}

	return nil
}

// conditions renders the WHERE clause shared by the buyer and seller lists.
func (q NegotiationQuery) conditions() (string, []any) {
	var builder queryBuilder

	if q.BuyerID > 0 {
		builder.add("buyer_id = ?", q.BuyerID)
	}
	if q.SellerID > 0 {
		builder.add("seller_id = ?", q.SellerID)
	}

	switch q.Tab {
	case CategoryGroupActive:
		builder.add("is_archived = 0")
	case CategoryGroupArchived:
		builder.add("is_archived = 1")
	}

	if q.Search != "" {
		// Matches the page filter: product title, supplier name or code.
		pattern := "%" + escapeLike(q.Search) + "%"
		builder.add(
			`(product_title LIKE ? ESCAPE '\' OR supplier_name LIKE ? ESCAPE '\' OR code LIKE ? ESCAPE '\')`,
			pattern, pattern, pattern,
		)
	}

	return builder.where(), builder.args
}

// Negotiations returns one page of matching threads plus the unpaged total,
// newest first like the negotiations page.
func (s *Store) Negotiations(ctx context.Context, q NegotiationQuery) ([]Negotiation, int, error) {
	where, args := q.conditions()

	var total int
	if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM negotiations"+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count negotiations: %w", err)
	}

	query := "SELECT " + negotiationColumns + " FROM negotiations" + where +
		" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"

	builder := queryBuilder{args: args}
	rows, err := s.conn.QueryContext(ctx, query, builder.page(q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("query negotiations: %w", err)
	}
	defer rows.Close()

	negotiations := make([]Negotiation, 0, q.Limit)
	for rows.Next() {
		negotiation, err := scanNegotiation(rows)
		if err != nil {
			return nil, 0, err
		}
		negotiations = append(negotiations, negotiation)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate negotiations: %w", err)
	}

	return negotiations, total, nil
}

// Negotiation returns a single thread, or ErrNotFound when the id is unknown.
func (s *Store) Negotiation(ctx context.Context, id int64) (Negotiation, error) {
	query := "SELECT " + negotiationColumns + " FROM negotiations WHERE id = ?"

	negotiation, err := scanNegotiation(s.conn.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Negotiation{}, ErrNotFound
	}
	if err != nil {
		return Negotiation{}, fmt.Errorf("query negotiation %d: %w", id, err)
	}

	return negotiation, nil
}

// NegotiationDetail loads one thread with its chat, its offers, the invoice
// preview built from its stored money fields and the order placed from it, when
// there is one.
func (s *Store) NegotiationDetail(ctx context.Context, id int64) (NegotiationDetail, error) {
	negotiation, err := s.Negotiation(ctx, id)
	if err != nil {
		return NegotiationDetail{}, err
	}

	messages, err := s.NegotiationMessages(ctx, id)
	if err != nil {
		return NegotiationDetail{}, err
	}

	proposals, err := s.NegotiationProposals(ctx, id)
	if err != nil {
		return NegotiationDetail{}, err
	}

	detail := NegotiationDetail{
		Negotiation: negotiation,
		Messages:    messages,
		Proposals:   proposals,
		Invoice:     negotiation.Invoice(),
	}

	order, err := s.OrderByNegotiation(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		// The deal is agreed but no order was placed from it yet.
	case err != nil:
		return NegotiationDetail{}, err
	default:
		detail.Order = &order
	}

	return detail, nil
}

// NegotiationMessages returns the chat of one thread, oldest bubble first.
func (s *Store) NegotiationMessages(ctx context.Context, negotiationID int64) ([]NegotiationMessage, error) {
	query := "SELECT " + negotiationMessageColumns +
		" FROM negotiation_messages WHERE negotiation_id = ? ORDER BY created_at ASC, id ASC"

	rows, err := s.conn.QueryContext(ctx, query, negotiationID)
	if err != nil {
		return nil, fmt.Errorf("query messages of negotiation %d: %w", negotiationID, err)
	}
	defer rows.Close()

	messages := make([]NegotiationMessage, 0, 8)
	for rows.Next() {
		message, err := scanNegotiationMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages of negotiation %d: %w", negotiationID, err)
	}

	return messages, nil
}

// NegotiationProposals returns the price offers of one thread, oldest first.
func (s *Store) NegotiationProposals(ctx context.Context, negotiationID int64) ([]NegotiationProposal, error) {
	query := "SELECT " + negotiationProposalColumns +
		" FROM negotiation_proposals WHERE negotiation_id = ? ORDER BY created_at ASC, id ASC"

	rows, err := s.conn.QueryContext(ctx, query, negotiationID)
	if err != nil {
		return nil, fmt.Errorf("query proposals of negotiation %d: %w", negotiationID, err)
	}
	defer rows.Close()

	proposals := make([]NegotiationProposal, 0, 4)
	for rows.Next() {
		proposal, err := scanNegotiationProposal(rows)
		if err != nil {
			return nil, err
		}
		proposals = append(proposals, proposal)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate proposals of negotiation %d: %w", negotiationID, err)
	}

	return proposals, nil
}

// CreateNegotiationMessage appends one bubble to a thread and touches the
// thread's updated_at.
func (s *Store) CreateNegotiationMessage(ctx context.Context, negotiationID int64, senderRole, senderName, body string, now int64) (NegotiationMessage, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return NegotiationMessage{}, fmt.Errorf("begin negotiation message: %w", err)
	}
	defer tx.Rollback()

	const insert = `
		INSERT INTO negotiation_messages (negotiation_id, sender_role, sender_name, body, created_at)
		VALUES (?, ?, ?, ?, ?)
		RETURNING id`

	message := NegotiationMessage{
		NegotiationID: negotiationID,
		SenderRole:    senderRole,
		SenderName:    senderName,
		Body:          body,
		CreatedAt:     now,
	}

	err = tx.QueryRowContext(ctx, insert, negotiationID, senderRole, senderName, body, now).Scan(&message.ID)
	if err != nil {
		return NegotiationMessage{}, fmt.Errorf("insert message of negotiation %d: %w", negotiationID, err)
	}

	if _, err := tx.ExecContext(ctx, "UPDATE negotiations SET updated_at = ? WHERE id = ?", now, negotiationID); err != nil {
		return NegotiationMessage{}, fmt.Errorf("touch negotiation %d: %w", negotiationID, err)
	}

	if err := tx.Commit(); err != nil {
		return NegotiationMessage{}, fmt.Errorf("commit message of negotiation %d: %w", negotiationID, err)
	}

	return message, nil
}

// CreateNegotiationProposal appends one pending offer to a thread and moves its
// last_offer_price to the offered price; no total is recomputed.
func (s *Store) CreateNegotiationProposal(ctx context.Context, negotiationID int64, offeredBy string, price int64, quantityLabel string, now int64) (NegotiationProposal, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return NegotiationProposal{}, fmt.Errorf("begin negotiation proposal: %w", err)
	}
	defer tx.Rollback()

	const insert = `
		INSERT INTO negotiation_proposals (negotiation_id, offered_by, price, quantity_label, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		RETURNING id`

	proposal := NegotiationProposal{
		NegotiationID: negotiationID,
		OfferedBy:     offeredBy,
		Price:         price,
		QuantityLabel: quantityLabel,
		Status:        ProposalPending,
		CreatedAt:     now,
	}

	err = tx.QueryRowContext(ctx, insert,
		negotiationID, offeredBy, price, quantityLabel, ProposalPending, now,
	).Scan(&proposal.ID)
	if err != nil {
		return NegotiationProposal{}, fmt.Errorf("insert proposal of negotiation %d: %w", negotiationID, err)
	}

	const touch = `UPDATE negotiations SET last_offer_price = ?, updated_at = ? WHERE id = ?`

	if _, err := tx.ExecContext(ctx, touch, price, now, negotiationID); err != nil {
		return NegotiationProposal{}, fmt.Errorf("update last offer of negotiation %d: %w", negotiationID, err)
	}

	if err := tx.Commit(); err != nil {
		return NegotiationProposal{}, fmt.Errorf("commit proposal of negotiation %d: %w", negotiationID, err)
	}

	return proposal, nil
}

// CreateNegotiation opens one thread for a buyer: the code and the invoice code
// continue the seed sequences, the seller is the account behind the product's
// supplier and the status is the negotiating one. The supplier fields and the
// base price come from the product the caller picked.
func (s *Store) CreateNegotiation(ctx context.Context, negotiation NewNegotiation) (Negotiation, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return Negotiation{}, fmt.Errorf("begin negotiation: %w", err)
	}
	defer tx.Rollback()

	const codeQuery = `SELECT code FROM negotiations WHERE code LIKE ?`

	code, err := nextSeedCode(ctx, tx, codeQuery, negotiationCodePrefix, negotiationCodeWidth)
	if err != nil {
		return Negotiation{}, err
	}

	const invoiceCodeQuery = `SELECT invoice_code FROM negotiations WHERE invoice_code LIKE ?`

	invoiceCode, err := nextSeedCode(ctx, tx, invoiceCodeQuery, invoiceCodePrefix, invoiceCodeWidth)
	if err != nil {
		return Negotiation{}, err
	}

	// rep_name and bags_text stay empty: a catalogue product knows neither the
	// supplier's representative nor its bagging, so the API does not invent one.
	const insert = `
		INSERT INTO negotiations (code, invoice_code, buyer_id, seller_id, product_id,
			product_title, supplier_name, rep_name, location, base_price, last_offer_price,
			unit_weight_label, bags_text, status, status_label, discount_percent, savings_amount,
			goods_total, shipping_cost, final_amount, image_url, is_archived, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, '', ?, ?, '', 0, 0, 0, 0, ?, 0, ?, ?)
		RETURNING id`

	var id int64
	err = tx.QueryRowContext(ctx, insert,
		code, invoiceCode, negotiation.BuyerID, negotiation.SellerID,
		negotiation.ProductID, negotiation.ProductTitle,
		negotiation.SupplierName, negotiation.Location, negotiation.BasePrice, negotiation.BasePrice,
		negotiation.UnitWeightLabel, NegotiationNegotiating, NegotiationLabelNegotiating,
		negotiation.ImageURL, negotiation.CreatedAt, negotiation.CreatedAt,
	).Scan(&id)
	if err != nil {
		return Negotiation{}, fmt.Errorf("insert negotiation %s: %w", code, err)
	}

	if err := tx.Commit(); err != nil {
		return Negotiation{}, fmt.Errorf("commit negotiation %s: %w", code, err)
	}

	return s.Negotiation(ctx, id)
}

// nextSeedCode returns the first free code of a seed sequence: the highest
// stored suffix of the same prefix plus one, padded like the seed rows
// ("NEGO-1405-03" → "NEGO-1405-04"). The query selects the stored values of
// one column and takes the prefix as its single LIKE argument.
func nextSeedCode(ctx context.Context, tx *sql.Tx, query, prefix string, width int) (string, error) {
	rows, err := tx.QueryContext(ctx, query, prefix+"%")
	if err != nil {
		return "", fmt.Errorf("query %q codes: %w", prefix, err)
	}
	defer rows.Close()

	highest := 0
	for rows.Next() {
		var stored string
		if err := rows.Scan(&stored); err != nil {
			return "", fmt.Errorf("scan code of %q: %w", prefix, err)
		}

		suffix, found := strings.CutPrefix(stored, prefix)
		if !found {
			continue
		}

		value, err := strconv.Atoi(suffix)
		if err != nil {
			continue
		}
		if value > highest {
			highest = value
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("iterate codes of %q: %w", prefix, err)
	}

	return fmt.Sprintf("%s%0*d", prefix, width, highest+1), nil
}

// AcceptNegotiationProposal accepts one pending seller offer, rejects every
// other pending offer of the thread and moves the negotiation to agreed. The
// money fields stay as stored: accepting never reprices the deal.
func (s *Store) AcceptNegotiationProposal(ctx context.Context, negotiationID, proposalID int64, now int64) (NegotiationProposal, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return NegotiationProposal{}, fmt.Errorf("begin proposal accept: %w", err)
	}
	defer tx.Rollback()

	query := "SELECT " + negotiationProposalColumns +
		" FROM negotiation_proposals WHERE id = ? AND negotiation_id = ?"

	proposal, err := scanNegotiationProposal(tx.QueryRowContext(ctx, query, proposalID, negotiationID))
	if errors.Is(err, sql.ErrNoRows) {
		return NegotiationProposal{}, ErrNotFound
	}
	if err != nil {
		return NegotiationProposal{}, fmt.Errorf("query proposal %d: %w", proposalID, err)
	}
	if proposal.Status != ProposalPending {
		return NegotiationProposal{}, ErrProposalNotPending
	}
	if proposal.OfferedBy != NegotiationPartySeller {
		return NegotiationProposal{}, ErrNotSellerProposal
	}

	const accept = `UPDATE negotiation_proposals SET status = ? WHERE id = ?`
	if _, err := tx.ExecContext(ctx, accept, ProposalAccepted, proposal.ID); err != nil {
		return NegotiationProposal{}, fmt.Errorf("accept proposal %d: %w", proposal.ID, err)
	}

	const rejectOthers = `
		UPDATE negotiation_proposals SET status = ?
		WHERE negotiation_id = ? AND status = ? AND id <> ?`

	_, err = tx.ExecContext(ctx, rejectOthers, ProposalRejected, negotiationID, ProposalPending, proposal.ID)
	if err != nil {
		return NegotiationProposal{}, fmt.Errorf("reject other proposals of negotiation %d: %w", negotiationID, err)
	}

	const agree = `UPDATE negotiations SET status = ?, status_label = ?, updated_at = ? WHERE id = ?`

	if _, err := tx.ExecContext(ctx, agree, NegotiationAgreed, NegotiationLabelAgreed, now, negotiationID); err != nil {
		return NegotiationProposal{}, fmt.Errorf("agree negotiation %d: %w", negotiationID, err)
	}

	if err := tx.Commit(); err != nil {
		return NegotiationProposal{}, fmt.Errorf("commit proposal accept: %w", err)
	}

	proposal.Status = ProposalAccepted

	return proposal, nil
}

// categoryGroupOf maps the stored flag onto the two tabs of the page.
func categoryGroupOf(archived bool) string {
	if archived {
		return CategoryGroupArchived
	}

	return CategoryGroupActive
}

// scanNegotiation reads one row selected with negotiationColumns and derives
// the page tab from is_archived.
func scanNegotiation(row interface{ Scan(...any) error }) (Negotiation, error) {
	var negotiation Negotiation
	err := row.Scan(
		&negotiation.ID, &negotiation.Code, &negotiation.InvoiceCode, &negotiation.BuyerID,
		&negotiation.SellerID, &negotiation.ProductID, &negotiation.ProductTitle,
		&negotiation.SupplierName, &negotiation.RepName, &negotiation.Location,
		&negotiation.BasePrice, &negotiation.LastOfferPrice, &negotiation.UnitWeightLabel,
		&negotiation.BagsText, &negotiation.Status, &negotiation.StatusLabel,
		&negotiation.DiscountPercent, &negotiation.SavingsAmount, &negotiation.GoodsTotal,
		&negotiation.ShippingCost, &negotiation.FinalAmount, &negotiation.ImageURL,
		&negotiation.IsArchived, &negotiation.CreatedAt, &negotiation.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Negotiation{}, err
		}
		return Negotiation{}, fmt.Errorf("scan negotiation: %w", err)
	}

	negotiation.CategoryGroup = categoryGroupOf(negotiation.IsArchived)

	return negotiation, nil
}

// scanNegotiationMessage reads one row selected with negotiationMessageColumns.
func scanNegotiationMessage(row interface{ Scan(...any) error }) (NegotiationMessage, error) {
	var message NegotiationMessage
	err := row.Scan(
		&message.ID, &message.NegotiationID, &message.SenderRole, &message.SenderName,
		&message.Body, &message.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return NegotiationMessage{}, err
		}
		return NegotiationMessage{}, fmt.Errorf("scan negotiation message: %w", err)
	}

	return message, nil
}

// scanNegotiationProposal reads one row selected with
// negotiationProposalColumns.
func scanNegotiationProposal(row interface{ Scan(...any) error }) (NegotiationProposal, error) {
	var proposal NegotiationProposal
	err := row.Scan(
		&proposal.ID, &proposal.NegotiationID, &proposal.OfferedBy, &proposal.Price,
		&proposal.QuantityLabel, &proposal.Status, &proposal.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return NegotiationProposal{}, err
		}
		return NegotiationProposal{}, fmt.Errorf("scan negotiation proposal: %w", err)
	}

	return proposal, nil
}
