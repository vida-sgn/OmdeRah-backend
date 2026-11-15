package main

import (
	"bytes"
	"fmt"
	"net/http"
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
func validStep1() step1Payload {
	return step1Payload{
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
func validStep2() step2Payload {
	return step2Payload{OwnerName: "علی محمدی", OwnerNationalCode: "0079123457"}
}

// validStep3 is a complete warehouse block with map coordinates.
func validStep3() step3Payload {
	latitude, longitude := 35.6892, 51.389

	return step3Payload{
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
func createDraft(t *testing.T, ts *testServer, seller testSession) db.RegistrationDetail {
	t.Helper()

	var registration db.RegistrationDetail
	ts.do(http.MethodPost, "/api/supplier-registrations", seller.token, validStep1()).
		requireStatus(t, http.StatusCreated).
		decode(t, &registration)

	return registration
}

// uploadBothDocuments uploads the two mandatory slots of the wizard.
func (ts *testServer) uploadBothDocuments(t *testing.T, registrationID int64, token string) {
	t.Helper()

	for _, docType := range []string{db.DocTypeBusinessLicense, db.DocTypeNationalIDCard} {
		ts.uploadDocument(registrationID, token, docType, docType+".png", pngHeader).
			requireStatus(t, http.StatusCreated)
	}
}

// TestRegistrationDraft covers opening the wizard: a first POST creates the
// draft and a second one resumes it instead of overwriting the saved fields.
func TestRegistrationDraft(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.freshSeller()

	registration := createDraft(t, ts, seller)

	requireEqual(t, "user", registration.UserID, seller.user.ID)
	requireEqual(t, "status", registration.Status, db.RegistrationDraft)
	requireEqual(t, "legal name", registration.LegalName, "بازرگانی نمونه البرز")
	requireEqual(t, "documents", len(registration.Documents), 0)
	requireEqual(t, "submitted at", registration.SubmittedAt, (*int64)(nil))

	// Re-posting the form answers the stored draft, not a new row and not an
	// overwrite of the fields already saved.
	res := ts.do(http.MethodPost, "/api/supplier-registrations", seller.token, map[string]any{
		"legal_name": "نام دیگری",
	}).requireStatus(t, http.StatusOK)

	var resumed db.RegistrationDetail
	res.decode(t, &resumed)
	requireEqual(t, "id", resumed.ID, registration.ID)
	requireEqual(t, "legal name", resumed.LegalName, "بازرگانی نمونه البرز")

	// The owner reads the same dossier through both read routes.
	var mine db.RegistrationDetail
	ts.do(http.MethodGet, "/api/supplier-registrations/me", seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &mine)
	requireEqual(t, "id", mine.ID, registration.ID)

	ts.do(http.MethodGet, fmt.Sprintf("/api/supplier-registrations/%d", registration.ID), seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &mine)
	requireEqual(t, "id", mine.ID, registration.ID)

	// Another seller may not read it.
	other := ts.freshSeller()
	res = ts.do(http.MethodGet, fmt.Sprintf("/api/supplier-registrations/%d", registration.ID), other.token, nil).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "the registration belongs to another account")

	res = ts.do(http.MethodGet, "/api/supplier-registrations/999", seller.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "registration not found")

	// An account that never started the wizard has nothing to resume.
	res = ts.do(http.MethodGet, "/api/supplier-registrations/me", other.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "no supplier registration for this account")
}

// TestRegistrationStepValidation covers the per-step 400 of the wizard: every
// rejected field is reported by name.
func TestRegistrationStepValidation(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.freshSeller()
	registration := createDraft(t, ts, seller)
	path := func(step int) string {
		return fmt.Sprintf("/api/supplier-registrations/%d/step%d", registration.ID, step)
	}

	res := ts.do(http.MethodPatch, path(1), seller.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)
	fields := res.fieldErrors(t)
	requireEqual(t, "legal_name", fields["legal_name"], "must be at least 3 characters")
	requireEqual(t, "national_id", fields["national_id"], "must be exactly 11 digits")
	requireEqual(t, "chamber_reg_no", fields["chamber_reg_no"], "must be 4 to 10 digits")
	requireEqual(t, "representative_mobile", fields["representative_mobile"], "must be 11 digits starting with 09")
	requireEqual(t, "landline", fields["landline"], "must be 11 digits starting with 0")

	res = ts.do(http.MethodPatch, path(2), seller.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)
	fields = res.fieldErrors(t)
	requireEqual(t, "owner_name", fields["owner_name"], "must be at least 3 characters")
	requireEqual(t, "owner_national_code", fields["owner_national_code"], "must be exactly 10 digits")

	res = ts.do(http.MethodPatch, path(3), seller.token, map[string]any{}).
		requireStatus(t, http.StatusBadRequest)
	fields = res.fieldErrors(t)
	requireEqual(t, "address", fields["address"], "must be at least 10 characters")
	requireEqual(t, "postal_code", fields["postal_code"], "must be exactly 10 digits")
	requireEqual(t, "warehouse_lat", fields["warehouse_lat"], "is required")
	requireEqual(t, "warehouse_lng", fields["warehouse_lng"], "is required")

	// The digit fields fold Persian digits, so a form typed in Persian digits
	// stores ASCII ones.
	step1 := validStep1()
	step1.NationalID = "۱۴۰۰۱۲۳۴۵۶۷"
	step1.RepresentativeMobile = "۰۹۱۲۱۲۳۴۵۶۷"

	var saved db.RegistrationDetail
	ts.do(http.MethodPatch, path(1), seller.token, step1).
		requireStatus(t, http.StatusOK).
		decode(t, &saved)
	requireEqual(t, "national id", saved.NationalID, "14001234567")
	requireEqual(t, "mobile", saved.RepresentativeMobile, "09121234567")

	var step2Saved, step3Saved db.RegistrationDetail
	ts.do(http.MethodPatch, path(2), seller.token, validStep2()).
		requireStatus(t, http.StatusOK).
		decode(t, &step2Saved)
	requireEqual(t, "owner", step2Saved.OwnerName, "علی محمدی")

	ts.do(http.MethodPatch, path(3), seller.token, validStep3()).
		requireStatus(t, http.StatusOK).
		decode(t, &step3Saved)
	requireEqual(t, "city", step3Saved.City, "تهران")
	requireEqual(t, "latitude", *step3Saved.WarehouseLat, 35.6892)
}

// TestRegistrationDocumentUpload covers the two mandatory slots: the type is
// checked, the bytes are sniffed and the size is capped.
func TestRegistrationDocumentUpload(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.freshSeller()
	registration := createDraft(t, ts, seller)

	res := ts.uploadDocument(registration.ID, seller.token, "passport", "passport.png", pngHeader).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t),
		`doc_type must be "business_license" or "national_id_card"`)

	// An empty form misses the file part.
	res = ts.uploadDocument(registration.ID, seller.token, db.DocTypeBusinessLicense, "", nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), `a file part named "file" is required`)

	// The declared type is ignored: a text file named .png is refused.
	res = ts.uploadDocument(registration.ID, seller.token, db.DocTypeBusinessLicense, "license.png", []byte("just text")).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t),
		"unsupported file type: only JPEG, PNG, WebP and PDF files are accepted")

	// One byte over the 10 MB cap is refused.
	oversized := append(slices.Clone(pngHeader), bytes.Repeat([]byte{0}, maxDocumentSize)...)
	res = ts.uploadDocument(registration.ID, seller.token, db.DocTypeBusinessLicense, "license.png", oversized).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "file is larger than 10 MB")

	// A valid upload lands in the private upload directory of the test server.
	var document db.RegistrationDocument
	ts.uploadDocument(registration.ID, seller.token, db.DocTypeBusinessLicense, "license.png", pngHeader).
		requireStatus(t, http.StatusCreated).
		decode(t, &document)

	requireEqual(t, "doc type", document.DocType, db.DocTypeBusinessLicense)
	requireEqual(t, "original name", document.OriginalName, "license.png")
	if !strings.HasPrefix(document.FilePath, filepath.ToSlash(ts.uploads())) {
		t.Fatalf("file path %q is outside the test upload directory %q", document.FilePath, ts.uploads())
	}
	if _, err := os.Stat(document.FilePath); err != nil {
		t.Fatalf("uploaded file is missing: %v", err)
	}
	if !strings.HasSuffix(document.FilePath, ".png") {
		t.Fatalf("file path %q does not keep the sniffed extension", document.FilePath)
	}

	// Re-uploading the same slot replaces the row and leaves one document.
	var detail db.RegistrationDetail
	ts.uploadDocument(registration.ID, seller.token, db.DocTypeBusinessLicense, "license-2.png", pngHeader).
		requireStatus(t, http.StatusCreated).
		decode(t, &document)
	requireEqual(t, "original name", document.OriginalName, "license-2.png")

	ts.do(http.MethodGet, fmt.Sprintf("/api/supplier-registrations/%d", registration.ID), seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &detail)
	requireEqual(t, "documents", len(detail.Documents), 1)
	requireEqual(t, "kept name", detail.Documents[0].OriginalName, "license-2.png")
}

// TestRegistrationSubmit covers the submission gate: the incomplete dossier
// lists every missing piece, a complete one is submitted once and freezes.
func TestRegistrationSubmit(t *testing.T) {
	ts := newTestServer(t)
	seller := ts.freshSeller()
	registration := createDraft(t, ts, seller)
	base := fmt.Sprintf("/api/supplier-registrations/%d", registration.ID)

	// Step 2, step 3 and both documents are still missing.
	res := ts.do(http.MethodPost, base+"/submit", seller.token, nil).
		requireStatus(t, http.StatusUnprocessableEntity)

	var incomplete struct {
		Error   string   `json:"error"`
		Missing []string `json:"missing"`
	}
	res.decode(t, &incomplete)
	requireEqual(t, "error", incomplete.Error, "the registration is incomplete")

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
	requireEqual(t, "missing pieces", len(incomplete.Missing), 11)

	// Completing the dossier opens the gate.
	ts.do(http.MethodPatch, base+"/step2", seller.token, validStep2()).requireStatus(t, http.StatusOK)
	ts.do(http.MethodPatch, base+"/step3", seller.token, validStep3()).requireStatus(t, http.StatusOK)
	ts.uploadBothDocuments(t, registration.ID, seller.token)

	var submitted db.RegistrationDetail
	ts.do(http.MethodPost, base+"/submit", seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &submitted)
	requireEqual(t, "status", submitted.Status, db.RegistrationSubmitted)
	requireEqual(t, "documents", len(submitted.Documents), 2)
	if submitted.SubmittedAt == nil {
		t.Fatal("submitted_at is empty")
	}

	// The tracking code is derived from the row id and is part of both the
	// submit answer and the dossier payload.
	wantCode := fmt.Sprintf("OMD-1405-%06d", registration.ID)
	requireEqual(t, "tracking code", submitted.TrackingCode, wantCode)

	var dossier db.RegistrationDetail
	ts.do(http.MethodGet, base, seller.token, nil).
		requireStatus(t, http.StatusOK).
		decode(t, &dossier)
	requireEqual(t, "dossier tracking code", dossier.TrackingCode, wantCode)

	// A submitted dossier cannot be submitted twice nor edited any more.
	res = ts.do(http.MethodPost, base+"/submit", seller.token, nil).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "only a draft registration can be submitted")

	res = ts.do(http.MethodPatch, base+"/step1", seller.token, validStep1()).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "only a draft registration can be edited")

	res = ts.uploadDocument(registration.ID, seller.token, db.DocTypeBusinessLicense, "license.png", pngHeader).
		requireStatus(t, http.StatusConflict)
	requireEqual(t, "error", res.errorMessage(t), "only a draft registration can be changed")
}

// TestRegistrationGuards covers the two guards in front of every wizard route.
func TestRegistrationGuards(t *testing.T) {
	ts := newTestServer(t)
	buyer := ts.freshBuyer()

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
		res := ts.do(request.method, request.path, buyer.token, request.body).
			requireStatus(t, http.StatusForbidden)
		requireEqual(t, "error", res.errorMessage(t), "only seller accounts may register as suppliers")

		res = ts.do(request.method, request.path, "", request.body).
			requireStatus(t, http.StatusUnauthorized)
		requireEqual(t, "error", res.errorMessage(t), "missing bearer token")
	}

	// The upload route guards the caller before it reads the multipart body.
	res := ts.uploadDocument(1, buyer.token, db.DocTypeBusinessLicense, "license.png", pngHeader).
		requireStatus(t, http.StatusForbidden)
	requireEqual(t, "error", res.errorMessage(t), "only seller accounts may register as suppliers")

	res = ts.uploadDocument(1, "", db.DocTypeBusinessLicense, "license.png", pngHeader).
		requireStatus(t, http.StatusUnauthorized)
	requireEqual(t, "error", res.errorMessage(t), "missing bearer token")

	// An unknown dossier of a seller is a 404, a malformed one a 400.
	seller := ts.freshSeller()
	res = ts.do(http.MethodGet, "/api/supplier-registrations/999", seller.token, nil).
		requireStatus(t, http.StatusNotFound)
	requireEqual(t, "error", res.errorMessage(t), "registration not found")

	res = ts.do(http.MethodGet, "/api/supplier-registrations/abc", seller.token, nil).
		requireStatus(t, http.StatusBadRequest)
	requireEqual(t, "error", res.errorMessage(t), "invalid registration id")
}
