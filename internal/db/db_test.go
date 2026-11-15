package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// openTestStore opens a private database in t.TempDir(), so no test ever sees
// backend/omderah.db or another test's rows.
func openTestStore(t *testing.T) *Store {
	t.Helper()

	store, err := Open(filepath.Join(t.TempDir(), "omderah.db"))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	// Cleanups run last in, first out: closing releases the WAL and SHM files
	// before t.TempDir() removes the directory.
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})

	return store
}

// countRows counts the rows of one seeded table.
func countRows(t *testing.T, store *Store, table string) int {
	t.Helper()

	var count int
	if err := store.conn.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return count
}

// TestOpenSeedsEveryTableOnce covers Open twice on the same file: the schema and
// the seed rows are applied on first start and never duplicated afterwards.
func TestOpenSeedsEveryTableOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "omderah.db")

	store, err := Open(path)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	seeded := map[string]int{
		"categories":             8,
		"products":               9,
		"suppliers":              3,
		"buy_requests":           3,
		"orders":                 5,
		"negotiations":           3,
		"negotiation_messages":   5,
		"negotiation_proposals":  3,
		"supplier_registrations": 1,
		"seller_stats":           4,
		"seller_chart_points":    5,
		"seller_funnel":          3,
		"registration_documents": 0,
	}

	for table, want := range seeded {
		if got := countRows(t, store, table); got != want {
			t.Errorf("%s rows = %d, want %d", table, got, want)
		}
	}
	if got := countRows(t, store, "users"); got != 2 {
		t.Errorf("users rows = %d, want 2", got)
	}

	// A row written between the two starts survives the re-run of the seeders.
	first, err := store.UpsertUser(context.Background(), "9130000000", "buyer", time.Now().Unix())
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen test database: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })

	for table, want := range seeded {
		if got := countRows(t, reopened, table); got != want {
			t.Errorf("%s rows after reopen = %d, want %d", table, got, want)
		}
	}
	if got := countRows(t, reopened, "users"); got != 3 {
		t.Errorf("users after reopen = %d, want 3", got)
	}

	user, err := reopened.UserByID(context.Background(), first.ID)
	if err != nil {
		t.Fatalf("load user after reopen: %v", err)
	}
	if user.Phone != "9130000000" {
		t.Errorf("phone = %q, want %q", user.Phone, "9130000000")
	}
}

// TestProductQueries covers the filters and the sort keys of the catalogue
// query, which the handler only forwards.
func TestProductQueries(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	products, total, err := store.Products(ctx, ProductQuery{Search: "برنج", Limit: 100})
	if err != nil {
		t.Fatalf("search products: %v", err)
	}
	if total != 6 || len(products) != 6 {
		t.Fatalf("search برنج = total %d, items %d, want 6 and 6", total, len(products))
	}

	products, total, err = store.Products(ctx, ProductQuery{
		Province: "مازندران", Sort: "cheapest", Limit: 100,
	})
	if err != nil {
		t.Fatalf("filter products: %v", err)
	}
	if total != 3 {
		t.Fatalf("مازندران total = %d, want 3", total)
	}
	if products[0].ID != 4 {
		t.Errorf("cheapest مازندران = %d, want 4", products[0].ID)
	}

	products, total, err = store.Products(ctx, ProductQuery{ReadyToShip: true, Limit: 100})
	if err != nil {
		t.Fatalf("filter ready to ship: %v", err)
	}
	if total != 7 {
		t.Fatalf("ready to ship total = %d, want 7", total)
	}
	for _, product := range products {
		if !product.ReadyToShip {
			t.Errorf("product %d is not ready to ship", product.ID)
		}
	}

	// Limits and offsets are passed straight through.
	page, total, err := store.Products(ctx, ProductQuery{Sort: "expensive", Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("page products: %v", err)
	}
	if total != 9 || len(page) != 2 {
		t.Fatalf("page = total %d, items %d, want 9 and 2", total, len(page))
	}
	if page[0].ID != 7 || page[1].ID != 2 {
		t.Errorf("page ids = %d, %d, want 7 and 2", page[0].ID, page[1].ID)
	}
}

// TestOpenMigratesLegacyProductsCategory covers the idempotent migration of an
// existing database: a products table created before products.category existed
// gains the column on the next start and gets the seed mapping backfilled into
// it, while a category set on purpose afterwards survives every later start.
func TestOpenMigratesLegacyProductsCategory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "omderah.db")

	store, err := Open(path)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	// Rebuild the table the way a database of the previous release looks: no
	// category column and no value in it. The index goes first, because SQLite
	// refuses to drop an indexed column.
	for _, statement := range []string{
		"DROP INDEX IF EXISTS products_category_idx",
		"ALTER TABLE products DROP COLUMN category",
	} {
		if _, err := store.conn.Exec(statement); err != nil {
			t.Fatalf("prepare the legacy table (%s): %v", statement, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close legacy database: %v", err)
	}

	for _, start := range []string{"first restart", "second restart"} {
		migrated, err := Open(path)
		if err != nil {
			t.Fatalf("%s: open migrated database: %v", start, err)
		}

		products, total, err := migrated.Products(ctx, ProductQuery{Category: CategoryAgriculture, Limit: 100})
		if err != nil {
			migrated.Close()
			t.Fatalf("%s: filter the backfilled catalogue: %v", start, err)
		}
		if total != 7 || len(products) != 7 {
			migrated.Close()
			t.Fatalf("%s: %s total = %d, items = %d, want 7 and 7",
				start, CategoryAgriculture, total, len(products))
		}

		// The two non-food rows get the other two categories, so no seed row is
		// left without one, and the index exists again.
		laptop, err := migrated.Product(ctx, 8)
		if err != nil {
			migrated.Close()
			t.Fatalf("%s: load the laptop: %v", start, err)
		}
		if laptop.Category != CategoryElectronics {
			migrated.Close()
			t.Errorf("%s: laptop category = %q, want %q", start, laptop.Category, CategoryElectronics)
		}

		var indexes int
		if err := migrated.conn.QueryRow(
			"SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'products_category_idx'",
		).Scan(&indexes); err != nil {
			migrated.Close()
			t.Fatalf("%s: count the category index: %v", start, err)
		}
		if indexes != 1 {
			migrated.Close()
			t.Errorf("%s: products_category_idx rows = %d, want 1", start, indexes)
		}

		if err := migrated.Close(); err != nil {
			t.Fatalf("%s: close migrated database: %v", start, err)
		}
	}

	// The backfill only fills empty values, so a category set by hand is never
	// rewritten by the next start.
	edited, err := Open(path)
	if err != nil {
		t.Fatalf("open the migrated database for editing: %v", err)
	}
	if _, err := edited.conn.Exec("UPDATE products SET category = ? WHERE id = 8", "دسته دستی"); err != nil {
		edited.Close()
		t.Fatalf("set a category by hand: %v", err)
	}
	if err := edited.Close(); err != nil {
		t.Fatalf("close the edited database: %v", err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("reopen the edited database: %v", err)
	}
	t.Cleanup(func() { again.Close() })

	kept, err := again.Product(ctx, 8)
	if err != nil {
		t.Fatalf("load the hand-edited row: %v", err)
	}
	if kept.Category != "دسته دستی" {
		t.Errorf("hand-edited category = %q, want %q", kept.Category, "دسته دستی")
	}
}

// TestOrderStatusHelpers covers the two pure helpers of the delivery flow.
func TestOrderStatusHelpers(t *testing.T) {
	steps := []struct {
		status string
		next   string
		ok     bool
		valid  bool
	}{
		{OrderProducing, OrderLoaded, true, true},
		{OrderLoaded, OrderTransit, true, true},
		{OrderTransit, OrderDelivered, true, true},
		{OrderDelivered, "", false, true},
		{"bogus", "", false, false},
	}

	for _, step := range steps {
		next, ok := NextOrderStatus(step.status)
		if next != step.next || ok != step.ok {
			t.Errorf("NextOrderStatus(%q) = %q, %v, want %q, %v",
				step.status, next, ok, step.next, step.ok)
		}
		if ValidOrderStatus(step.status) != step.valid {
			t.Errorf("ValidOrderStatus(%q) = %v, want %v",
				step.status, !step.valid, step.valid)
		}
	}

	// Every seeded stage is valid, an empty one is not.
	if !ValidOrderStatus(OrderDelivered) || ValidOrderStatus("") {
		t.Error("ValidOrderStatus disagrees with the four stages")
	}
}

// TestCreateOrderContinuesSequence covers the store-level insert: the number
// continues the seed sequence and the row starts at the producing stage.
func TestCreateOrderContinuesSequence(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	buyer, err := store.UpsertUser(ctx, seedBuyerPhone, "buyer", seedEpoch)
	if err != nil {
		t.Fatalf("load seeded buyer: %v", err)
	}

	order, err := store.CreateOrder(ctx, NewOrder{
		NegotiationID:    2,
		BuyerID:          buyer.ID,
		ProductID:        productRef(7),
		ProductTitle:     "پسته اکبری صادراتی",
		UnitPrice:        820000,
		SupplierName:     "خشکبار سبز کرمان",
		SupplierLocation: "کرمان",
		QuantityLabel:    "۱۰۰ کیلوگرم",
		TotalPrice:       84000000,
		CreatedAt:        time.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	if order.OrderNumber != "1405-0843" {
		t.Errorf("order number = %q, want %q", order.OrderNumber, "1405-0843")
	}
	if order.Status != OrderProducing {
		t.Errorf("status = %q, want %q", order.Status, OrderProducing)
	}
	if order.NegotiationID == nil || *order.NegotiationID != 2 {
		t.Errorf("negotiation_id = %v, want 2", order.NegotiationID)
	}

	// A thread owns at most one order: the unique index refuses a second row.
	if _, err := store.CreateOrder(ctx, NewOrder{
		NegotiationID: 2,
		BuyerID:       buyer.ID,
		CreatedAt:     time.Now().Unix(),
	}); err == nil {
		t.Fatal("a second order of the same negotiation was accepted")
	}

	// The status update overwrites the row and the detail lookup finds it.
	updated, err := store.UpdateOrderStatus(ctx, order.ID, OrderTransit)
	if err != nil {
		t.Fatalf("update order status: %v", err)
	}
	if updated.Status != OrderTransit {
		t.Errorf("status = %q, want %q", updated.Status, OrderTransit)
	}

	if _, err := store.Order(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown order error = %v, want ErrNotFound", err)
	}
}

// TestCreateNegotiationContinuesSequence covers the store-level insert of a
// thread: both codes continue their seed sequences and the supplier block is
// copied from the product the caller passed.
func TestCreateNegotiationContinuesSequence(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	sellerID, err := store.SellerIDByLegalName(ctx, seedSellerRegistrationValues.LegalName)
	if err != nil {
		t.Fatalf("resolve seeded seller: %v", err)
	}

	buyer, err := store.UpsertUser(ctx, seedBuyerPhone, "buyer", seedEpoch)
	if err != nil {
		t.Fatalf("load seeded buyer: %v", err)
	}

	negotiation, err := store.CreateNegotiation(ctx, NewNegotiation{
		BuyerID:         buyer.ID,
		SellerID:        sellerID,
		ProductID:       1,
		ProductTitle:    "برنج طارم هاشمی درجه یک",
		SupplierName:    seedSellerRegistrationValues.LegalName,
		Location:        "مازندران · بابل",
		BasePrice:       128000,
		UnitWeightLabel: "۵۰۰ کیلوگرم",
		CreatedAt:       time.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("create negotiation: %v", err)
	}

	if negotiation.Code != "NEGO-1405-04" {
		t.Errorf("code = %q, want %q", negotiation.Code, "NEGO-1405-04")
	}
	if negotiation.InvoiceCode != "INV-1405-8822" {
		t.Errorf("invoice code = %q, want %q", negotiation.InvoiceCode, "INV-1405-8822")
	}
	if negotiation.BasePrice != 128000 || negotiation.LastOfferPrice != 128000 {
		t.Errorf("prices = %d/%d, want 128000/128000",
			negotiation.BasePrice, negotiation.LastOfferPrice)
	}
	if negotiation.RepName != "" || negotiation.BagsText != "" {
		t.Errorf("rep/bags = %q/%q, want both empty", negotiation.RepName, negotiation.BagsText)
	}
	if negotiation.Status != NegotiationNegotiating {
		t.Errorf("status = %q, want %q", negotiation.Status, NegotiationNegotiating)
	}
	if negotiation.SellerID == nil || *negotiation.SellerID != sellerID {
		t.Errorf("seller_id = %v, want %d", negotiation.SellerID, sellerID)
	}
}

// TestAcceptNegotiationProposalRules covers the four answers of the accept call.
func TestAcceptNegotiationProposalRules(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	// Proposal 1 is the pending seller offer of thread 1.
	proposal, err := store.AcceptNegotiationProposal(ctx, 1, 1, time.Now().Unix())
	if err != nil {
		t.Fatalf("accept pending proposal: %v", err)
	}
	if proposal.Status != ProposalAccepted {
		t.Errorf("status = %q, want %q", proposal.Status, ProposalAccepted)
	}

	negotiation, err := store.Negotiation(ctx, 1)
	if err != nil {
		t.Fatalf("load agreed thread: %v", err)
	}
	if negotiation.Status != NegotiationAgreed {
		t.Errorf("thread status = %q, want %q", negotiation.Status, NegotiationAgreed)
	}
	// Accepting never reprices the stored deal.
	if negotiation.GoodsTotal != 630000000 || negotiation.FinalAmount != 633000000 {
		t.Errorf("money = %d/%d, want 630000000/633000000",
			negotiation.GoodsTotal, negotiation.FinalAmount)
	}

	// The same proposal is no longer pending.
	if _, err := store.AcceptNegotiationProposal(ctx, 1, 1, time.Now().Unix()); !errors.Is(err, ErrProposalNotPending) {
		t.Errorf("second accept = %v, want ErrProposalNotPending", err)
	}

	// Proposal 3 is a pending buyer offer: only sellers propose for acceptance.
	if _, err := store.AcceptNegotiationProposal(ctx, 3, 3, time.Now().Unix()); !errors.Is(err, ErrNotSellerProposal) {
		t.Errorf("buyer proposal accept = %v, want ErrNotSellerProposal", err)
	}

	// Proposal 2 is already accepted in thread 2.
	if _, err := store.AcceptNegotiationProposal(ctx, 2, 2, time.Now().Unix()); !errors.Is(err, ErrProposalNotPending) {
		t.Errorf("accepted proposal accept = %v, want ErrProposalNotPending", err)
	}

	// Unknown ids miss.
	if _, err := store.AcceptNegotiationProposal(ctx, 1, 999, time.Now().Unix()); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown proposal = %v, want ErrNotFound", err)
	}
	if _, err := store.AcceptNegotiationProposal(ctx, 1, 3, time.Now().Unix()); !errors.Is(err, ErrNotFound) {
		t.Errorf("proposal of another thread = %v, want ErrNotFound", err)
	}

	detail, err := store.NegotiationDetail(ctx, 1)
	if err != nil {
		t.Fatalf("load detail: %v", err)
	}
	if len(detail.Proposals) != 1 || detail.Proposals[0].Status != ProposalAccepted {
		t.Errorf("proposals = %+v, want one accepted row", detail.Proposals)
	}
	if detail.Order != nil {
		t.Error("a thread without an order carries one")
	}
}

// TestOTPStoreRules covers the four statements behind the OTP flow: a new code
// kills the previous one, a failed attempt counts towards the budget, the fifth
// attempt burns the code, and the rate limit counts every issued code.
func TestOTPStoreRules(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	phone := "9151234567"
	now := time.Now().Unix()

	if err := store.CreateOTP(ctx, phone, "1111", "buyer", now+120, now); err != nil {
		t.Fatalf("create first code: %v", err)
	}
	if err := store.CreateOTP(ctx, phone, "2222", "buyer", now+120, now+1); err != nil {
		t.Fatalf("create second code: %v", err)
	}

	otp, err := store.LatestOTP(ctx, phone)
	if err != nil {
		t.Fatalf("load latest code: %v", err)
	}
	if otp.Code != "2222" {
		t.Errorf("latest code = %q, want %q", otp.Code, "2222")
	}

	// The older code was killed, so it is no longer the newest usable one.
	if otp.ID <= 1 {
		t.Errorf("latest code id = %d, want the newer row", otp.ID)
	}

	// Five wrong guesses spend the budget and burn the code.
	for attempt := int64(1); attempt <= 5; attempt++ {
		count, err := store.RegisterFailedAttempt(ctx, otp.ID, 5)
		if err != nil {
			t.Fatalf("register attempt %d: %v", attempt, err)
		}
		if count != attempt {
			t.Errorf("attempt count = %d, want %d", count, attempt)
		}
	}
	if _, err := store.LatestOTP(ctx, phone); !errors.Is(err, ErrNotFound) {
		t.Errorf("burned code = %v, want ErrNotFound", err)
	}

	// Every issued code counts towards the hourly limit, used or not.
	count, err := store.CountOTPsSince(ctx, phone, now-3600)
	if err != nil {
		t.Fatalf("count codes: %v", err)
	}
	if count != 2 {
		t.Errorf("codes in the last hour = %d, want 2", count)
	}

	// MarkOTPUsed burns a fresh code in one statement.
	if err := store.CreateOTP(ctx, phone, "3333", "buyer", now+120, now+2); err != nil {
		t.Fatalf("create third code: %v", err)
	}
	fresh, err := store.LatestOTP(ctx, phone)
	if err != nil {
		t.Fatalf("load fresh code: %v", err)
	}
	if err := store.MarkOTPUsed(ctx, fresh.ID); err != nil {
		t.Fatalf("mark code used: %v", err)
	}
	if _, err := store.LatestOTP(ctx, phone); !errors.Is(err, ErrNotFound) {
		t.Errorf("used code = %v, want ErrNotFound", err)
	}
}

// TestUpsertUserKeepsRole covers the first-login rule: the account keeps the
// role it was created with, whatever the new code requested.
func TestUpsertUserKeepsRole(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	phone := "9161234567"

	user, err := store.UpsertUser(ctx, phone, "seller", 1000)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if user.Role != "seller" {
		t.Errorf("role = %q, want %q", user.Role, "seller")
	}

	again, err := store.UpsertUser(ctx, phone, "buyer", 2000)
	if err != nil {
		t.Fatalf("upsert existing user: %v", err)
	}
	if again.ID != user.ID {
		t.Errorf("id = %d, want %d", again.ID, user.ID)
	}
	if again.Role != "seller" {
		t.Errorf("role after second login = %q, want %q", again.Role, "seller")
	}
	if again.CreatedAt != 1000 {
		t.Errorf("created_at = %d, want 1000", again.CreatedAt)
	}

	if _, err := store.UserByID(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user = %v, want ErrNotFound", err)
	}
}

// TestSellerIDByLegalName covers the by-name link between a catalogue row and
// the seller account behind it.
func TestSellerIDByLegalName(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	sellerID, err := store.SellerIDByLegalName(ctx, seedSellerRegistrationValues.LegalName)
	if err != nil {
		t.Fatalf("resolve seller: %v", err)
	}

	user, err := store.UserByID(ctx, sellerID)
	if err != nil {
		t.Fatalf("load seller account: %v", err)
	}
	if user.Role != "seller" || user.Phone != seedSellerPhone {
		t.Errorf("account = %q/%q, want seller/%q", user.Role, user.Phone, seedSellerPhone)
	}

	// A supplier name without a dossier resolves to nothing.
	if _, err := store.SellerIDByLegalName(ctx, "بازرگانی برنج شمال"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown supplier = %v, want ErrNotFound", err)
	}
}

// TestRegistrationLifecycle covers the store side of the wizard: one dossier
// per account, documents replaced in place, a draft submitted only once and the
// counts the dashboard reads.
func TestRegistrationLifecycle(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	seller, err := store.UpsertUser(ctx, "9171234567", "seller", 1000)
	if err != nil {
		t.Fatalf("create seller: %v", err)
	}

	step1 := Step1Fields{
		LegalName:            "بازرگانی نمونه البرز",
		BusinessType:         "شرکت با مسئولیت محدود",
		NationalID:           "14001234567",
		EconomicCode:         "411234567891",
		ChamberRegNo:         "12345",
		ActivityField:        "عمده‌فروشی مواد غذایی",
		RepresentativeName:   "علی محمدی",
		RepresentativeRole:   "مدیر فروش",
		RepresentativeMobile: "09121234567",
		Landline:             "02133445566",
	}

	registration, created, err := store.CreateRegistration(ctx, seller.ID, step1, 1000)
	if err != nil {
		t.Fatalf("create registration: %v", err)
	}
	if !created {
		t.Fatal("first create did not report a new draft")
	}
	if registration.Status != RegistrationDraft {
		t.Errorf("status = %q, want %q", registration.Status, RegistrationDraft)
	}

	// A second create returns the stored draft, even with other fields.
	step1.LegalName = "نام دیگری"
	same, created, err := store.CreateRegistration(ctx, seller.ID, step1, 2000)
	if err != nil {
		t.Fatalf("re-create registration: %v", err)
	}
	if created {
		t.Error("second create reported a new draft")
	}
	if same.ID != registration.ID || same.LegalName != "بازرگانی نمونه البرز" {
		t.Errorf("draft = %d/%q, want %d/%q",
			same.ID, same.LegalName, registration.ID, "بازرگانی نمونه البرز")
	}

	// The steps overwrite their own group of columns only.
	if err := store.UpdateStep2(ctx, registration.ID, Step2Fields{
		OwnerName: "علی محمدی", OwnerNationalCode: "0079123457",
	}, 3000); err != nil {
		t.Fatalf("update step 2: %v", err)
	}
	if err := store.UpdateStep3(ctx, registration.ID, Step3Fields{
		Province: "تهران", City: "تهران", Address: "تهران، جاده مخصوص کرج، انبار شماره ۱۲",
		WarehouseName: "انبار مرکزی", PostalCode: "1345678901",
		Latitude: 35.6892, Longitude: 51.389,
	}, 4000); err != nil {
		t.Fatalf("update step 3: %v", err)
	}

	// Re-uploading one slot replaces its row and hands back the old path.
	if _, _, err := store.SaveDocument(ctx, registration.ID, DocTypeBusinessLicense, "uploads/a.png", "a.png", 5000); err != nil {
		t.Fatalf("save document: %v", err)
	}
	document, previous, err := store.SaveDocument(ctx, registration.ID, DocTypeBusinessLicense, "uploads/b.png", "b.png", 6000)
	if err != nil {
		t.Fatalf("replace document: %v", err)
	}
	if previous != "uploads/a.png" {
		t.Errorf("previous path = %q, want %q", previous, "uploads/a.png")
	}
	if document.FilePath != "uploads/b.png" {
		t.Errorf("stored path = %q, want %q", document.FilePath, "uploads/b.png")
	}

	detail, err := store.Registration(ctx, registration.ID)
	if err != nil {
		t.Fatalf("load registration: %v", err)
	}
	if len(detail.Documents) != 1 || detail.Documents[0].OriginalName != "b.png" {
		t.Errorf("documents = %+v, want one replaced row", detail.Documents)
	}
	if detail.City != "تهران" || detail.OwnerName != "علی محمدی" {
		t.Errorf("steps were not merged: city %q, owner %q", detail.City, detail.OwnerName)
	}

	// The draft is submitted once; the status guard refuses the second call.
	submitted, err := store.SubmitRegistration(ctx, registration.ID, 7000)
	if err != nil || !submitted {
		t.Fatalf("submit registration = %v, %v, want true, nil", submitted, err)
	}
	submitted, err = store.SubmitRegistration(ctx, registration.ID, 8000)
	if err != nil || submitted {
		t.Fatalf("second submit = %v, %v, want false, nil", submitted, err)
	}

	detail, err = store.Registration(ctx, registration.ID)
	if err != nil {
		t.Fatalf("reload registration: %v", err)
	}
	if detail.Status != RegistrationSubmitted || detail.SubmittedAt == nil {
		t.Errorf("status = %q, submitted_at = %v, want submitted with a stamp",
			detail.Status, detail.SubmittedAt)
	}

	// The dashboard counts see the published product and the orders of the
	// legal name, but no open thread of this seller.
	product, err := store.CreateProduct(ctx, NewProduct{
		Title:            "عدس سبز درشت",
		SupplierName:     detail.LegalName,
		SupplierLocation: "تهران · تهران",
		Province:         "تهران",
		MinOrderValue:    1000,
		MinOrderLabel:    "۱,۰۰۰ کیلوگرم",
		PriceFrom:        64000,
		Unit:             "تومان / کیلوگرم",
		CreatedBy:        seller.ID,
	})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	if product.CreatedBy == nil || *product.CreatedBy != seller.ID {
		t.Errorf("created_by = %v, want %d", product.CreatedBy, seller.ID)
	}

	counts, err := store.SellerCounts(ctx, seller.ID)
	if err != nil {
		t.Fatalf("seller counts: %v", err)
	}
	if counts.OpenNegotiations != 0 || counts.TotalProducts != 1 || counts.TotalOrders != 0 {
		t.Errorf("counts = %+v, want 0 open, 1 product, 0 orders", counts)
	}

	seedCounts, err := store.SellerCounts(ctx, mustSellerID(t, store))
	if err != nil {
		t.Fatalf("seeded seller counts: %v", err)
	}
	if seedCounts.OpenNegotiations != 2 || seedCounts.TotalProducts != 0 || seedCounts.TotalOrders != 1 {
		t.Errorf("seeded counts = %+v, want 2 open, 0 products, 1 order", seedCounts)
	}

	// A dossier id that does not exist is a not-found, not an empty row.
	if _, err := store.Registration(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown registration = %v, want ErrNotFound", err)
	}
}

// mustSellerID resolves the seeded seller account id.
func mustSellerID(t *testing.T, store *Store) int64 {
	t.Helper()

	id, err := store.SellerIDByLegalName(context.Background(), seedSellerRegistrationValues.LegalName)
	if err != nil {
		t.Fatalf("resolve seeded seller: %v", err)
	}

	return id
}

// TestCategoryList covers the ordering of the category strip.
func TestCategoryList(t *testing.T) {
	store := openTestStore(t)

	categories, err := store.Categories(context.Background())
	if err != nil {
		t.Fatalf("load categories: %v", err)
	}
	if len(categories) != 8 {
		t.Fatalf("categories = %d, want 8", len(categories))
	}
	if categories[0].Slug != "agriculture-food" || categories[0].ProductCount != 23000 {
		t.Errorf("first category = %+v, want agriculture-food with 23000 products", categories[0])
	}
}

// TestSuppliersAndBuyRequests covers the two public lists at the store level.
func TestSuppliersAndBuyRequests(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	suppliers, total, err := store.Suppliers(ctx, 100, 0)
	if err != nil {
		t.Fatalf("load suppliers: %v", err)
	}
	if total != 3 || len(suppliers) != 3 {
		t.Fatalf("suppliers = %d/%d, want 3/3", total, len(suppliers))
	}

	detail, err := store.Supplier(ctx, 1)
	if err != nil {
		t.Fatalf("load supplier: %v", err)
	}
	if detail.Name != "خشکبار سبز کرمان" || len(detail.Products) != 1 || detail.Products[0].ID != 7 {
		t.Errorf("supplier 1 = %q with %d products, want خشکبار سبز کرمان with product 7",
			detail.Name, len(detail.Products))
	}

	requests, total, err := store.BuyRequests(ctx, 100, 0)
	if err != nil {
		t.Fatalf("load buy requests: %v", err)
	}
	if total != 3 || len(requests) != 3 {
		t.Fatalf("buy requests = %d/%d, want 3/3", total, len(requests))
	}

	// The seeded requests all belong to the seeded buyer.
	owned, total, err := store.BuyRequestsByBuyer(ctx, mustBuyerID(t, store), 100, 0)
	if err != nil {
		t.Fatalf("load buyer requests: %v", err)
	}
	if total != 3 || len(owned) != 3 {
		t.Errorf("buyer requests = %d/%d, want 3/3", total, len(owned))
	}
}

// mustBuyerID resolves the seeded buyer account id.
func mustBuyerID(t *testing.T, store *Store) int64 {
	t.Helper()

	buyer, err := store.UpsertUser(context.Background(), seedBuyerPhone, "buyer", seedEpoch)
	if err != nil {
		t.Fatalf("load seeded buyer: %v", err)
	}

	return buyer.ID
}
