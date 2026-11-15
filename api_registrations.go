package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
)

const (
	// maxDocumentSize caps one uploaded licence or ID card; it matches the
	// "حداکثر ۱۰ مگابایت" helper text of components/register/DocumentUpload.tsx.
	maxDocumentSize = 10 << 20
	// maxMultipartOverhead covers the multipart boundary, the part headers and
	// the doc_type field that travel with the file.
	maxMultipartOverhead = 64 << 10
	// maxOriginalNameLength keeps a client supplied file name from bloating a row.
	maxOriginalNameLength = 255
)

// step1Payload is the body of POST /api/supplier-registrations and
// PATCH /api/supplier-registrations/{id}/step1.
type step1Payload struct {
	LegalName            string `json:"legal_name"`
	BusinessType         string `json:"business_type"`
	NationalID           string `json:"national_id"`
	EconomicCode         string `json:"economic_code"`
	ChamberRegNo         string `json:"chamber_reg_no"`
	ActivityField        string `json:"activity_field"`
	RepresentativeName   string `json:"representative_name"`
	RepresentativeRole   string `json:"representative_role"`
	RepresentativeMobile string `json:"representative_mobile"`
	Landline             string `json:"landline"`
}

// step2Payload is the body of PATCH /api/supplier-registrations/{id}/step2.
type step2Payload struct {
	OwnerName         string `json:"owner_name"`
	OwnerNationalCode string `json:"owner_national_code"`
}

// step3Payload is the body of PATCH /api/supplier-registrations/{id}/step3.
type step3Payload struct {
	Province      string   `json:"province"`
	City          string   `json:"city"`
	Address       string   `json:"address"`
	WarehouseName string   `json:"warehouse_name"`
	PostalCode    string   `json:"postal_code"`
	WarehouseLat  *float64 `json:"warehouse_lat"`
	WarehouseLng  *float64 `json:"warehouse_lng"`
}

// handleCreateRegistration starts (or resumes) the caller's supplier dossier,
// storing the step-1 fields. An account has at most one dossier.
func (s *server) handleCreateRegistration(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	var payload step1Payload
	if !decodeJSON(w, r, &payload) {
		return
	}

	// A dossier that already exists is returned as-is: re-posting the form must
	// never overwrite a saved draft.
	existing, err := s.store.RegistrationByUser(r.Context(), claims.UserID)
	if err == nil {
		writeJSON(w, http.StatusOK, existing)
		return
	}
	if !errors.Is(err, db.ErrNotFound) {
		log.Printf("create registration: load dossier of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the registration")
		return
	}

	payload.normalize()
	if fields := collect(payload.issues()); len(fields) > 0 {
		writeValidation(w, fields)
		return
	}

	registration, created, err := s.store.CreateRegistration(r.Context(), claims.UserID, payload.fields(), time.Now().Unix())
	if err != nil {
		log.Printf("create registration for user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not create the registration")
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}

	writeJSON(w, status, registration)
}

// handleMyRegistration returns the caller's dossier with its documents.
func (s *server) handleMyRegistration(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, err := s.store.RegistrationByUser(r.Context(), claims.UserID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no supplier registration for this account")
		return
	}
	if err != nil {
		log.Printf("my registration: load dossier of user %d: %v", claims.UserID, err)
		writeError(w, http.StatusInternalServerError, "could not load the registration")
		return
	}

	writeJSON(w, http.StatusOK, registration)
}

// handleRegistration returns one dossier with its documents; only its owner may
// read it.
func (s *server) handleRegistration(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, ok := s.registrationForOwner(w, r, claims)
	if !ok {
		return
	}

	writeJSON(w, http.StatusOK, registration)
}

// handleStep1 overwrites the business and representative fields of a draft.
func (s *server) handleStep1(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, ok := s.registrationForOwner(w, r, claims)
	if !ok {
		return
	}
	if !requireDraft(w, registration, "edited") {
		return
	}

	var payload step1Payload
	if !decodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := collect(payload.issues()); len(fields) > 0 {
		writeValidation(w, fields)
		return
	}

	if err := s.store.UpdateStep1(r.Context(), registration.ID, payload.fields(), time.Now().Unix()); err != nil {
		log.Printf("update step 1 of registration %d: %v", registration.ID, err)
		writeError(w, http.StatusInternalServerError, "could not save the registration")
		return
	}

	s.writeRegistration(w, r, registration.ID)
}

// handleStep2 overwrites the licence/identity owner fields of a draft.
func (s *server) handleStep2(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, ok := s.registrationForOwner(w, r, claims)
	if !ok {
		return
	}
	if !requireDraft(w, registration, "edited") {
		return
	}

	var payload step2Payload
	if !decodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := collect(payload.issues()); len(fields) > 0 {
		writeValidation(w, fields)
		return
	}

	if err := s.store.UpdateStep2(r.Context(), registration.ID, payload.fields(), time.Now().Unix()); err != nil {
		log.Printf("update step 2 of registration %d: %v", registration.ID, err)
		writeError(w, http.StatusInternalServerError, "could not save the registration")
		return
	}

	s.writeRegistration(w, r, registration.ID)
}

// handleStep3 overwrites the warehouse address and the map coordinates of a
// draft.
func (s *server) handleStep3(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, ok := s.registrationForOwner(w, r, claims)
	if !ok {
		return
	}
	if !requireDraft(w, registration, "edited") {
		return
	}

	var payload step3Payload
	if !decodeJSON(w, r, &payload) {
		return
	}

	payload.normalize()
	if fields := collect(payload.issues()); len(fields) > 0 {
		writeValidation(w, fields)
		return
	}

	if err := s.store.UpdateStep3(r.Context(), registration.ID, payload.fields(), time.Now().Unix()); err != nil {
		log.Printf("update step 3 of registration %d: %v", registration.ID, err)
		writeError(w, http.StatusInternalServerError, "could not save the registration")
		return
	}

	s.writeRegistration(w, r, registration.ID)
}

// handleUploadDocument stores one licence or ID card of a draft. The multipart
// form carries the file in the "file" field and its slot in "doc_type".
func (s *server) handleUploadDocument(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, ok := s.registrationForOwner(w, r, claims)
	if !ok {
		return
	}
	if !requireDraft(w, registration, "changed") {
		return
	}

	// Cap the whole body so an oversized upload is rejected before it is read.
	r.Body = http.MaxBytesReader(w, r.Body, maxDocumentSize+maxMultipartOverhead)

	file, header, err := r.FormFile("file")
	if err != nil {
		// MaxBytesReader trips while the parts are parsed; the file is the only
		// large part of the request, so report it as the oversized one.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusBadRequest, "file is larger than 10 MB")
			return
		}

		writeError(w, http.StatusBadRequest, `a file part named "file" is required`)
		return
	}
	defer file.Close()

	docType := strings.TrimSpace(r.FormValue("doc_type"))
	if !validDocType(docType) {
		writeError(w, http.StatusBadRequest, `doc_type must be "business_license" or "national_id_card"`)
		return
	}

	data, err := io.ReadAll(io.LimitReader(file, maxDocumentSize+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the uploaded file")
		return
	}
	if len(data) > maxDocumentSize {
		writeError(w, http.StatusBadRequest, "file is larger than 10 MB")
		return
	}

	// The type is sniffed from the bytes, not trusted from the client header.
	extension, ok := documentExtension(http.DetectContentType(data))
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported file type: only JPEG, PNG, WebP and PDF files are accepted")
		return
	}

	name, err := randomFileName(extension)
	if err != nil {
		log.Printf("upload document: generate file name: %v", err)
		writeError(w, http.StatusInternalServerError, "could not store the file")
		return
	}

	if err := os.MkdirAll(s.uploadDir, 0o755); err != nil {
		log.Printf("upload document: create %s: %v", s.uploadDir, err)
		writeError(w, http.StatusInternalServerError, "could not store the file")
		return
	}

	if err := os.WriteFile(filepath.Join(s.uploadDir, name), data, 0o644); err != nil {
		log.Printf("upload document: write %s: %v", name, err)
		writeError(w, http.StatusInternalServerError, "could not store the file")
		return
	}

	storedPath := path.Join(filepath.ToSlash(s.uploadDir), name)

	document, previous, err := s.store.SaveDocument(
		r.Context(), registration.ID, docType, storedPath, safeOriginalName(header.Filename), time.Now().Unix(),
	)
	if err != nil {
		// Drop the freshly written file so no orphan stays behind.
		if removeErr := os.Remove(filepath.Join(s.uploadDir, name)); removeErr != nil {
			log.Printf("upload document: remove %s: %v", name, removeErr)
		}
		log.Printf("upload document: save document of registration %d: %v", registration.ID, err)
		writeError(w, http.StatusInternalServerError, "could not store the document")
		return
	}

	// Re-uploading the same slot replaces the file on disk as well.
	if previous != "" {
		if err := os.Remove(filepath.FromSlash(previous)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("upload document: remove replaced file %s: %v", previous, err)
		}
	}

	writeJSON(w, http.StatusCreated, document)
}

// handleSubmitRegistration validates the whole dossier and moves it from draft
// to submitted.
func (s *server) handleSubmitRegistration(w http.ResponseWriter, r *http.Request) {
	claims, ok := s.sellerOnly(w, r)
	if !ok {
		return
	}

	registration, ok := s.registrationForOwner(w, r, claims)
	if !ok {
		return
	}
	if !requireDraft(w, registration, "submitted") {
		return
	}

	if missing := missingPieces(registration); len(missing) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "the registration is incomplete",
			"missing": missing,
		})
		return
	}

	submitted, err := s.store.SubmitRegistration(r.Context(), registration.ID, time.Now().Unix())
	if err != nil {
		log.Printf("submit registration %d: %v", registration.ID, err)
		writeError(w, http.StatusInternalServerError, "could not submit the registration")
		return
	}
	if !submitted {
		writeError(w, http.StatusConflict, "only a draft registration can be submitted")
		return
	}

	s.writeRegistration(w, r, registration.ID)
}

// sellerOnly rejects callers that are not sellers: the supplier wizard only
// exists for the seller role of the login form.
func (s *server) sellerOnly(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := claimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return nil, false
	}

	if claims.Role != auth.RoleSeller {
		writeError(w, http.StatusForbidden, "only seller accounts may register as suppliers")
		return nil, false
	}

	return claims, true
}

// registrationForOwner loads the dossier named by the {id} path value and
// rejects callers that do not own it.
func (s *server) registrationForOwner(w http.ResponseWriter, r *http.Request, claims *auth.Claims) (db.RegistrationDetail, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid registration id")
		return db.RegistrationDetail{}, false
	}

	registration, err := s.store.Registration(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "registration not found")
		return db.RegistrationDetail{}, false
	}
	if err != nil {
		log.Printf("get registration %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load the registration")
		return db.RegistrationDetail{}, false
	}

	if registration.UserID != claims.UserID {
		writeError(w, http.StatusForbidden, "the registration belongs to another account")
		return db.RegistrationDetail{}, false
	}

	return registration, true
}

// requireDraft rejects a write on a dossier that left the draft status.
func requireDraft(w http.ResponseWriter, registration db.RegistrationDetail, action string) bool {
	if registration.Status != db.RegistrationDraft {
		writeError(w, http.StatusConflict, "only a draft registration can be "+action)
		return false
	}

	return true
}

// writeRegistration answers with the freshly reloaded dossier after a write.
func (s *server) writeRegistration(w http.ResponseWriter, r *http.Request, id int64) {
	registration, err := s.store.Registration(r.Context(), id)
	if err != nil {
		log.Printf("reload registration %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "could not load the registration")
		return
	}

	writeJSON(w, http.StatusOK, registration)
}

// writeValidation answers 400 with the per-field messages of the payload.
func writeValidation(w http.ResponseWriter, fields map[string]string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"error":  "validation failed",
		"fields": fields,
	})
}

// missingPieces lists the paths of the required fields and documents that are
// still empty, ordered like the wizard.
func missingPieces(registration db.RegistrationDetail) []string {
	steps := []struct {
		name   string
		issues []fieldIssue
	}{
		{"step1", step1PayloadOf(registration.Registration).issues()},
		{"step2", step2PayloadOf(registration.Registration).issues()},
		{"step3", step3PayloadOf(registration.Registration).issues()},
	}

	missing := make([]string, 0, 16)
	for _, step := range steps {
		for _, issue := range step.issues {
			if issue.issue != "" {
				missing = append(missing, step.name+"."+issue.name)
			}
		}
	}

	uploaded := make(map[string]bool, len(registration.Documents))
	for _, document := range registration.Documents {
		uploaded[document.DocType] = true
	}

	// Both slots of the legal-status step are mandatory (* in DocumentUpload).
	for _, docType := range []string{db.DocTypeBusinessLicense, db.DocTypeNationalIDCard} {
		if !uploaded[docType] {
			missing = append(missing, "documents."+docType)
		}
	}

	return missing
}

// fieldIssue names a rejected field and the reason; an empty issue means the
// value is acceptable.
type fieldIssue struct {
	name  string
	issue string
}

// collect keeps only the offending fields, so an empty result means the payload
// passed every rule.
func collect(issues []fieldIssue) map[string]string {
	fields := make(map[string]string, len(issues))
	for _, issue := range issues {
		if issue.issue != "" {
			fields[issue.name] = issue.issue
		}
	}

	return fields
}

// requireNotEmpty rejects a blank or whitespace-only value.
func requireNotEmpty(value string) string {
	if strings.TrimSpace(value) == "" {
		return "is required"
	}

	return ""
}

// requireAtLeast rejects a value shorter than minRunes (rune based, so Persian
// names count as characters).
func requireAtLeast(value string, minRunes int) string {
	if utf8.RuneCountInString(strings.TrimSpace(value)) < minRunes {
		return fmt.Sprintf("must be at least %d characters", minRunes)
	}

	return ""
}

// requireDigits rejects a value that is not exactly n ASCII digits.
func requireDigits(value string, n int) string {
	if !isDigits(value) || len(value) != n {
		return fmt.Sprintf("must be exactly %d digits", n)
	}

	return ""
}

// requireDigitsBetween rejects a value outside the min..max digit range.
func requireDigitsBetween(value string, minDigits, maxDigits int) string {
	if !isDigits(value) || len(value) < minDigits || len(value) > maxDigits {
		return fmt.Sprintf("must be %d to %d digits", minDigits, maxDigits)
	}

	return ""
}

// requireDigitsPrefixed rejects a value that is not n digits starting with
// prefix (mobile 09…, landline 0…).
func requireDigitsPrefixed(value string, n int, prefix string) string {
	if !isDigits(value) || len(value) != n || !strings.HasPrefix(value, prefix) {
		return fmt.Sprintf("must be %d digits starting with %s", n, prefix)
	}

	return ""
}

// requireLatitude rejects a missing or out-of-range map latitude.
func requireLatitude(value *float64) string {
	switch {
	case value == nil:
		return "is required"
	case *value < -90 || *value > 90:
		return "must be between -90 and 90"
	}

	return ""
}

// requireLongitude rejects a missing or out-of-range map longitude.
func requireLongitude(value *float64) string {
	switch {
	case value == nil:
		return "is required"
	case *value < -180 || *value > 180:
		return "must be between -180 and 180"
	}

	return ""
}

// isDigits reports whether value is non-empty and made of ASCII digits only.
func isDigits(value string) bool {
	if value == "" {
		return false
	}

	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}

// foldDigits converts Persian and Arabic-Indic digits to ASCII, mirroring
// toEnglishDigits in lib/format.ts: the wizard only ever stores ASCII digits.
func foldDigits(value string) string {
	var builder strings.Builder

	for _, char := range value {
		switch {
		case char >= '۰' && char <= '۹': // Persian digits
			builder.WriteRune('0' + (char - '۰'))
		case char >= '٠' && char <= '٩': // Arabic-Indic digits
			builder.WriteRune('0' + (char - '٠'))
		default:
			builder.WriteRune(char)
		}
	}

	return builder.String()
}

// normalize trims the text fields and folds the numeric ones before validation.
func (p *step1Payload) normalize() {
	p.LegalName = strings.TrimSpace(p.LegalName)
	p.BusinessType = strings.TrimSpace(p.BusinessType)
	p.NationalID = foldDigits(strings.TrimSpace(p.NationalID))
	p.EconomicCode = foldDigits(strings.TrimSpace(p.EconomicCode))
	p.ChamberRegNo = foldDigits(strings.TrimSpace(p.ChamberRegNo))
	p.ActivityField = strings.TrimSpace(p.ActivityField)
	p.RepresentativeName = strings.TrimSpace(p.RepresentativeName)
	p.RepresentativeRole = strings.TrimSpace(p.RepresentativeRole)
	p.RepresentativeMobile = foldDigits(strings.TrimSpace(p.RepresentativeMobile))
	p.Landline = foldDigits(strings.TrimSpace(p.Landline))
}

// normalize trims the owner fields and folds the national code.
func (p *step2Payload) normalize() {
	p.OwnerName = strings.TrimSpace(p.OwnerName)
	p.OwnerNationalCode = foldDigits(strings.TrimSpace(p.OwnerNationalCode))
}

// normalize trims the address fields and folds the postal code.
func (p *step3Payload) normalize() {
	p.Province = strings.TrimSpace(p.Province)
	p.City = strings.TrimSpace(p.City)
	p.Address = strings.TrimSpace(p.Address)
	p.WarehouseName = strings.TrimSpace(p.WarehouseName)
	p.PostalCode = foldDigits(strings.TrimSpace(p.PostalCode))
}

// issues reports the first problem of every step-1 field, in form order.
func (p step1Payload) issues() []fieldIssue {
	return []fieldIssue{
		{"legal_name", requireAtLeast(p.LegalName, 3)},
		{"business_type", requireNotEmpty(p.BusinessType)},
		{"national_id", requireDigits(p.NationalID, 11)},
		{"economic_code", requireDigits(p.EconomicCode, 12)},
		// The frontend accepts 4 digits and caps the input at 10.
		{"chamber_reg_no", requireDigitsBetween(p.ChamberRegNo, 4, 10)},
		{"activity_field", requireNotEmpty(p.ActivityField)},
		{"representative_name", requireAtLeast(p.RepresentativeName, 3)},
		{"representative_role", requireAtLeast(p.RepresentativeRole, 2)},
		{"representative_mobile", requireDigitsPrefixed(p.RepresentativeMobile, 11, "09")},
		{"landline", requireDigitsPrefixed(p.Landline, 11, "0")},
	}
}

// issues reports the first problem of every step-2 field, in form order.
func (p step2Payload) issues() []fieldIssue {
	return []fieldIssue{
		{"owner_name", requireAtLeast(p.OwnerName, 3)},
		{"owner_national_code", requireDigits(p.OwnerNationalCode, 10)},
	}
}

// issues reports the first problem of every step-3 field, in form order.
func (p step3Payload) issues() []fieldIssue {
	return []fieldIssue{
		{"province", requireNotEmpty(p.Province)},
		{"city", requireAtLeast(p.City, 2)},
		{"address", requireAtLeast(p.Address, 10)},
		{"warehouse_name", requireAtLeast(p.WarehouseName, 2)},
		{"postal_code", requireDigits(p.PostalCode, 10)},
		{"warehouse_lat", requireLatitude(p.WarehouseLat)},
		{"warehouse_lng", requireLongitude(p.WarehouseLng)},
	}
}

// fields converts a validated step-1 payload into storage columns.
func (p step1Payload) fields() db.Step1Fields {
	return db.Step1Fields{
		LegalName:            p.LegalName,
		BusinessType:         p.BusinessType,
		NationalID:           p.NationalID,
		EconomicCode:         p.EconomicCode,
		ChamberRegNo:         p.ChamberRegNo,
		ActivityField:        p.ActivityField,
		RepresentativeName:   p.RepresentativeName,
		RepresentativeRole:   p.RepresentativeRole,
		RepresentativeMobile: p.RepresentativeMobile,
		Landline:             p.Landline,
	}
}

// fields converts a validated step-2 payload into storage columns.
func (p step2Payload) fields() db.Step2Fields {
	return db.Step2Fields{OwnerName: p.OwnerName, OwnerNationalCode: p.OwnerNationalCode}
}

// fields converts a validated step-3 payload into storage columns.
func (p step3Payload) fields() db.Step3Fields {
	fields := db.Step3Fields{
		Province:      p.Province,
		City:          p.City,
		Address:       p.Address,
		WarehouseName: p.WarehouseName,
		PostalCode:    p.PostalCode,
	}

	if p.WarehouseLat != nil {
		fields.Latitude = *p.WarehouseLat
	}
	if p.WarehouseLng != nil {
		fields.Longitude = *p.WarehouseLng
	}

	return fields
}

// step1PayloadOf projects a stored dossier back onto the step-1 payload, so the
// submit check reuses the PATCH rules instead of duplicating them.
func step1PayloadOf(registration db.Registration) step1Payload {
	return step1Payload{
		LegalName:            registration.LegalName,
		BusinessType:         registration.BusinessType,
		NationalID:           registration.NationalID,
		EconomicCode:         registration.EconomicCode,
		ChamberRegNo:         registration.ChamberRegNo,
		ActivityField:        registration.ActivityField,
		RepresentativeName:   registration.RepresentativeName,
		RepresentativeRole:   registration.RepresentativeRole,
		RepresentativeMobile: registration.RepresentativeMobile,
		Landline:             registration.Landline,
	}
}

// step2PayloadOf projects a stored dossier back onto the step-2 payload.
func step2PayloadOf(registration db.Registration) step2Payload {
	return step2Payload{
		OwnerName:         registration.OwnerName,
		OwnerNationalCode: registration.OwnerNationalCode,
	}
}

// step3PayloadOf projects a stored dossier back onto the step-3 payload.
func step3PayloadOf(registration db.Registration) step3Payload {
	return step3Payload{
		Province:      registration.Province,
		City:          registration.City,
		Address:       registration.Address,
		WarehouseName: registration.WarehouseName,
		PostalCode:    registration.PostalCode,
		WarehouseLat:  registration.WarehouseLat,
		WarehouseLng:  registration.WarehouseLng,
	}
}

// validDocType reports whether docType is one of the two upload slots.
func validDocType(docType string) bool {
	return docType == db.DocTypeBusinessLicense || docType == db.DocTypeNationalIDCard
}

// documentExtension maps a sniffed content type onto the stored extension,
// mirroring the accept list of components/register/DocumentUpload.tsx.
func documentExtension(contentType string) (string, bool) {
	switch contentType {
	case "image/jpeg":
		return ".jpg", true
	case "image/png":
		return ".png", true
	case "image/webp":
		return ".webp", true
	case "application/pdf":
		return ".pdf", true
	default:
		return "", false
	}
}

// randomFileName builds an unguessable upload name with the given extension.
func randomFileName(extension string) (string, error) {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate upload name: %w", err)
	}

	return hex.EncodeToString(buffer) + extension, nil
}

// safeOriginalName keeps only the last path element of the client file name.
func safeOriginalName(name string) string {
	name = strings.TrimSpace(name)

	if index := strings.LastIndexAny(name, `/\`); index >= 0 {
		name = name[index+1:]
	}
	if name == "" {
		return "document"
	}
	if len(name) > maxOriginalNameLength {
		// Cut from the front so the extension survives.
		return name[len(name)-maxOriginalNameLength:]
	}

	return name
}
