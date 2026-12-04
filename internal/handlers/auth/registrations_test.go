package auth_test

import (
	"bytes"
	"fmt"
	"net/http"
	authhandler "omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/testutil"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"omderah-backend/internal/db"
)

// pngHeader is enough for http.DetectContentType to recognise an image/png
// upload; the handler sniffs the type from the bytes, not from the file name.
var pngHeader = []byte("\x89PNG\r\n\x1a\n")

// validStep1 is a complete business block, so a test only has to change the
// field it is about.
func validStep1() authhandler.Step1Payload {
	return authhandler.Step1Payload{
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
}

// validStep2 is a complete licence/identity-owner block.
func validStep2() authhandler.Step2Payload {
	return authhandler.Step2Payload{OwnerName: "علی محمدی", OwnerNationalCode: "0079123457"}
}

// validStep3 is a complete warehouse block with map coordinates.
func validStep3() authhandler.Step3Payload {
	latitude, longitude := 35.6892, 51.389

	return authhandler.Step3Payload{
		Province:      "تهران",
		City:          "تهران",
		Address:       "تهران، جاده مخصوص کرج، انبار شماره ۱۲",
		WarehouseName: "انبار مرکزی",
		PostalCode:    "1345678901",
		WarehouseLat:  &latitude,
		WarehouseLng:  &longitude,
	}
}

// createDraft starts the dossier of a fresh seller and returns it.
func createDraft(t *testing.T, ts *testutil.TestServer, seller testutil.TestSession) db.RegistrationDetail {
	t.Helper()

	var registration db.RegistrationDetail
	ts.Do(http.MethodPost, "/api/supplier-registrations", seller.Token, validStep1()).
		RequireStatus(t, http.StatusCreated).
		Decode(t, &registration)

	return registration
}

// TestRegistrationDraft covers opening the wizard: a first POST creates the
// draft and a second one resumes it instead of overwriting the saved fields.
func TestRegistrationDraft(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.FreshSeller()

	registration := createDraft(t, ts, seller)

	testutil.RequireEqual(t, "user", registration.UserID, seller.User.ID)
	testutil.RequireEqual(t, "status", registration.Status, db.RegistrationDraft)
	testutil.RequireEqual(t, "legal name", registration.LegalName, "بازرگانی نمونه البرز")
	testutil.RequireEqual(t, "documents", len(registration.Documents), 0)
	testutil.RequireEqual(t, "submitted at", registration.SubmittedAt, (*int64)(nil))

	// Re-posting the form answers the stored draft, not a new row and not an
	// overwrite of the fields already saved.
	res := ts.Do(http.MethodPost, "/api/supplier-registrations", seller.Token, map[string]any{
		"legal_name": "نام دیگری",
	}).RequireStatus(t, http.StatusOK)

	var resumed db.RegistrationDetail
	res.Decode(t, &resumed)
	testutil.RequireEqual(t, "id", resumed.ID, registration.ID)
	testutil.RequireEqual(t, "legal name", resumed.LegalName, "بازرگانی نمونه البرز")

	// The owner reads the same dossier through both read routes.
	var mine db.RegistrationDetail
	ts.Do(http.MethodGet, "/api/supplier-registrations/me", seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &mine)
	testutil.RequireEqual(t, "id", mine.ID, registration.ID)

	ts.Do(http.MethodGet, fmt.Sprintf("/api/supplier-registrations/%d", registration.ID), seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &mine)
	testutil.RequireEqual(t, "id", mine.ID, registration.ID)

	// Another seller may not read it.
	other := ts.FreshSeller()
	res = ts.Do(http.MethodGet, fmt.Sprintf("/api/supplier-registrations/%d", registration.ID), other.Token, nil).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "the registration belongs to another account")

	res = ts.Do(http.MethodGet, "/api/supplier-registrations/999", seller.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "registration not found")

	// An account that never started the wizard has nothing to resume.
	res = ts.Do(http.MethodGet, "/api/supplier-registrations/me", other.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "no supplier registration for this account")
}

// TestRegistrationStepValidation covers the per-step 400 of the wizard: every
// rejected field is reported by name.
func TestRegistrationStepValidation(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.FreshSeller()
	registration := createDraft(t, ts, seller)
	path := func(step int) string {
		return fmt.Sprintf("/api/supplier-registrations/%d/step%d", registration.ID, step)
	}

	res := ts.Do(http.MethodPatch, path(1), seller.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)
	fields := res.FieldErrors(t)
	testutil.RequireEqual(t, "legal_name", fields["legal_name"], "must be at least 3 characters")
	testutil.RequireEqual(t, "national_id", fields["national_id"], "must be exactly 11 digits")
	testutil.RequireEqual(t, "chamber_reg_no", fields["chamber_reg_no"], "must be 4 to 10 digits")
	testutil.RequireEqual(t, "representative_mobile", fields["representative_mobile"], "must be 11 digits starting with 09")
	testutil.RequireEqual(t, "landline", fields["landline"], "must be 11 digits starting with 0")

	res = ts.Do(http.MethodPatch, path(2), seller.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)
	fields = res.FieldErrors(t)
	testutil.RequireEqual(t, "owner_name", fields["owner_name"], "must be at least 3 characters")
	testutil.RequireEqual(t, "owner_national_code", fields["owner_national_code"], "must be exactly 10 digits")

	res = ts.Do(http.MethodPatch, path(3), seller.Token, map[string]any{}).
		RequireStatus(t, http.StatusBadRequest)
	fields = res.FieldErrors(t)
	testutil.RequireEqual(t, "address", fields["address"], "must be at least 10 characters")
	testutil.RequireEqual(t, "postal_code", fields["postal_code"], "must be exactly 10 digits")
	testutil.RequireEqual(t, "warehouse_lat", fields["warehouse_lat"], "is required")
	testutil.RequireEqual(t, "warehouse_lng", fields["warehouse_lng"], "is required")

	// The digit fields fold Persian digits, so a form typed in Persian digits
	// stores ASCII ones.
	step1 := validStep1()
	step1.NationalID = "۱۴۰۰۱۲۳۴۵۶۷"
	step1.RepresentativeMobile = "۰۹۱۲۱۲۳۴۵۶۷"

	var saved db.RegistrationDetail
	ts.Do(http.MethodPatch, path(1), seller.Token, step1).
		RequireStatus(t, http.StatusOK).
		Decode(t, &saved)
	testutil.RequireEqual(t, "national id", saved.NationalID, "14001234567")
	testutil.RequireEqual(t, "mobile", saved.RepresentativeMobile, "09121234567")

	var step2Saved, step3Saved db.RegistrationDetail
	ts.Do(http.MethodPatch, path(2), seller.Token, validStep2()).
		RequireStatus(t, http.StatusOK).
		Decode(t, &step2Saved)
	testutil.RequireEqual(t, "owner", step2Saved.OwnerName, "علی محمدی")

	ts.Do(http.MethodPatch, path(3), seller.Token, validStep3()).
		RequireStatus(t, http.StatusOK).
		Decode(t, &step3Saved)
	testutil.RequireEqual(t, "city", step3Saved.City, "تهران")
	testutil.RequireEqual(t, "latitude", *step3Saved.WarehouseLat, 35.6892)
}

// TestRegistrationDocumentUpload covers the two mandatory slots: the type is
// checked, the bytes are sniffed and the size is capped.
func TestRegistrationDocumentUpload(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.FreshSeller()
	registration := createDraft(t, ts, seller)

	res := ts.UploadDocument(registration.ID, seller.Token, "passport", "passport.png", pngHeader).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t),
		`doc_type must be "business_license" or "national_id_card"`)

	// An empty form misses the file part.
	res = ts.UploadDocument(registration.ID, seller.Token, db.DocTypeBusinessLicense, "", nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), `a file part named "file" is required`)

	// The declared type is ignored: a text file named .png is refused.
	res = ts.UploadDocument(registration.ID, seller.Token, db.DocTypeBusinessLicense, "license.png", []byte("just text")).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t),
		"unsupported file type: only JPEG, PNG, WebP and PDF files are accepted")

	// One byte over the 10 MB cap is refused.
	oversized := append(slices.Clone(pngHeader), bytes.Repeat([]byte{0}, authhandler.MaxDocumentSize)...)
	res = ts.UploadDocument(registration.ID, seller.Token, db.DocTypeBusinessLicense, "license.png", oversized).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "file is larger than 10 MB")

	// A valid upload lands in the private upload directory of the test server.
	var document db.RegistrationDocument
	ts.UploadDocument(registration.ID, seller.Token, db.DocTypeBusinessLicense, "license.png", pngHeader).
		RequireStatus(t, http.StatusCreated).
		Decode(t, &document)

	testutil.RequireEqual(t, "doc type", document.DocType, db.DocTypeBusinessLicense)
	testutil.RequireEqual(t, "original name", document.OriginalName, "license.png")
	if !strings.HasPrefix(document.FilePath, filepath.ToSlash(ts.Uploads())) {
		t.Fatalf("file path %q is outside the test upload directory %q", document.FilePath, ts.Uploads())
	}
	if _, err := os.Stat(document.FilePath); err != nil {
		t.Fatalf("uploaded file is missing: %v", err)
	}
	if !strings.HasSuffix(document.FilePath, ".png") {
		t.Fatalf("file path %q does not keep the sniffed extension", document.FilePath)
	}

	// Re-uploading the same slot replaces the row and leaves one document.
	var detail db.RegistrationDetail
	ts.UploadDocument(registration.ID, seller.Token, db.DocTypeBusinessLicense, "license-2.png", pngHeader).
		RequireStatus(t, http.StatusCreated).
		Decode(t, &document)
	testutil.RequireEqual(t, "original name", document.OriginalName, "license-2.png")

	ts.Do(http.MethodGet, fmt.Sprintf("/api/supplier-registrations/%d", registration.ID), seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &detail)
	testutil.RequireEqual(t, "documents", len(detail.Documents), 1)
	testutil.RequireEqual(t, "kept name", detail.Documents[0].OriginalName, "license-2.png")
}

// TestRegistrationSubmit covers the submission gate: the incomplete dossier
// lists every missing piece, a complete one is submitted once and freezes.
func TestRegistrationSubmit(t *testing.T) {
	ts := testutil.NewTestServer(t)
	seller := ts.FreshSeller()
	registration := createDraft(t, ts, seller)
	base := fmt.Sprintf("/api/supplier-registrations/%d", registration.ID)

	// Step 2, step 3 and both documents are still missing.
	res := ts.Do(http.MethodPost, base+"/submit", seller.Token, nil).
		RequireStatus(t, http.StatusUnprocessableEntity)

	var incomplete struct {
		Error   string   `json:"error"`
		Missing []string `json:"missing"`
	}
	res.Decode(t, &incomplete)
	testutil.RequireEqual(t, "error", incomplete.Error, "the registration is incomplete")

	for _, piece := range []string{
		"step2.owner_name",
		"step2.owner_national_code",
		"step3.province",
		"step3.warehouse_lat",
		"documents.business_license",
		"documents.national_id_card",
	} {
		if !slices.Contains(incomplete.Missing, piece) {
			t.Errorf("missing %q is not reported: %v", piece, incomplete.Missing)
		}
	}
	testutil.RequireEqual(t, "missing pieces", len(incomplete.Missing), 11)

	// Completing the dossier opens the gate.
	ts.Do(http.MethodPatch, base+"/step2", seller.Token, validStep2()).RequireStatus(t, http.StatusOK)
	ts.Do(http.MethodPatch, base+"/step3", seller.Token, validStep3()).RequireStatus(t, http.StatusOK)
	ts.UploadBothDocuments(t, registration.ID, seller.Token)

	var submitted db.RegistrationDetail
	ts.Do(http.MethodPost, base+"/submit", seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &submitted)
	testutil.RequireEqual(t, "status", submitted.Status, db.RegistrationSubmitted)
	testutil.RequireEqual(t, "documents", len(submitted.Documents), 2)
	if submitted.SubmittedAt == nil {
		t.Fatal("submitted_at is empty")
	}

	// The tracking code is derived from the row id and is part of both the
	// submit answer and the dossier payload.
	wantCode := fmt.Sprintf("OMD-1405-%06d", registration.ID)
	testutil.RequireEqual(t, "tracking code", submitted.TrackingCode, wantCode)

	var dossier db.RegistrationDetail
	ts.Do(http.MethodGet, base, seller.Token, nil).
		RequireStatus(t, http.StatusOK).
		Decode(t, &dossier)
	testutil.RequireEqual(t, "dossier tracking code", dossier.TrackingCode, wantCode)

	// A submitted dossier cannot be submitted twice nor edited any more.
	res = ts.Do(http.MethodPost, base+"/submit", seller.Token, nil).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only a draft registration can be submitted")

	res = ts.Do(http.MethodPatch, base+"/step1", seller.Token, validStep1()).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only a draft registration can be edited")

	res = ts.UploadDocument(registration.ID, seller.Token, db.DocTypeBusinessLicense, "license.png", pngHeader).
		RequireStatus(t, http.StatusConflict)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only a draft registration can be changed")
}

// TestRegistrationGuards covers the two guards in front of every wizard route.
func TestRegistrationGuards(t *testing.T) {
	ts := testutil.NewTestServer(t)
	buyer := ts.FreshBuyer()

	for _, request := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/supplier-registrations", validStep1()},
		{http.MethodGet, "/api/supplier-registrations/me", nil},
		{http.MethodGet, "/api/supplier-registrations/1", nil},
		{http.MethodPatch, "/api/supplier-registrations/1/step1", validStep1()},
		{http.MethodPatch, "/api/supplier-registrations/1/step2", validStep2()},
		{http.MethodPatch, "/api/supplier-registrations/1/step3", validStep3()},
		{http.MethodPost, "/api/supplier-registrations/1/submit", nil},
	} {
		res := ts.Do(request.method, request.path, buyer.Token, request.body).
			RequireStatus(t, http.StatusForbidden)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts may register as suppliers")

		res = ts.Do(request.method, request.path, "", request.body).
			RequireStatus(t, http.StatusUnauthorized)
		testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")
	}

	// The upload route guards the caller before it reads the multipart body.
	res := ts.UploadDocument(1, buyer.Token, db.DocTypeBusinessLicense, "license.png", pngHeader).
		RequireStatus(t, http.StatusForbidden)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "only seller accounts may register as suppliers")

	res = ts.UploadDocument(1, "", db.DocTypeBusinessLicense, "license.png", pngHeader).
		RequireStatus(t, http.StatusUnauthorized)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "missing bearer token")

	// An unknown dossier of a seller is a 404, a malformed one a 400.
	seller := ts.FreshSeller()
	res = ts.Do(http.MethodGet, "/api/supplier-registrations/999", seller.Token, nil).
		RequireStatus(t, http.StatusNotFound)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "registration not found")

	res = ts.Do(http.MethodGet, "/api/supplier-registrations/abc", seller.Token, nil).
		RequireStatus(t, http.StatusBadRequest)
	testutil.RequireEqual(t, "error", res.ErrorMessage(t), "invalid registration id")
}
