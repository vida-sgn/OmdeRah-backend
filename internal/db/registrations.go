package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Registration statuses. The wizard only creates drafts; an operator moves a
// dossier through the review states.
const (
	RegistrationDraft       = "draft"
	RegistrationSubmitted   = "submitted"
	RegistrationUnderReview = "under_review"
	RegistrationApproved    = "approved"
	RegistrationRejected    = "rejected"
	RegistrationSuspended   = "suspended"
)

// Document slots of the legal-status step
// (app/(auth)/supplier-register/legal-status/page.tsx): the business licence and
// the representative's national ID card. Both are marked required there.
const (
	DocTypeBusinessLicense = "business_license"
	DocTypeNationalIDCard  = "national_id_card"
)

// trackingCodePrefix starts the reference of a submitted dossier; the
// registration id follows zero padded to six digits ("OMD-1405-000001").
const trackingCodePrefix = "OMD-1405-"

// trackingCodeSQL renders TrackingCode in SQL, so the migration and the seller
// seeder can stamp rows whose id is only known to the database.
const trackingCodeSQL = `printf('OMD-1405-%06d', id)`

// TrackingCode renders the reference of one registration.
func TrackingCode(id int64) string {
	return fmt.Sprintf("%s%06d", trackingCodePrefix, id)
}

// Registration is the supplier onboarding dossier of one seller account. The
// three wizard steps map onto the three groups of columns.
type Registration struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"user_id"`
	Status string `json:"status"`

	/* step 1 — business and representative */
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

	/* step 2 — licence/identity owner */
	OwnerName         string `json:"owner_name"`
	OwnerNationalCode string `json:"owner_national_code"`

	/* step 3 — warehouse location */
	Province      string   `json:"province"`
	City          string   `json:"city"`
	Address       string   `json:"address"`
	WarehouseName string   `json:"warehouse_name"`
	PostalCode    string   `json:"postal_code"`
	WarehouseLat  *float64 `json:"warehouse_lat"`
	WarehouseLng  *float64 `json:"warehouse_lng"`

	// TrackingCode is the reference the applicant quotes to support
	// ("OMD-1405-000001"); it is stamped on submit and stays empty on a draft.
	TrackingCode string `json:"tracking_code"`

	StatusReason string `json:"status_reason,omitempty"`
	ReviewedAt   *int64 `json:"reviewed_at,omitempty"`
	ReviewedBy   *int64 `json:"reviewed_by,omitempty"`

	SubmittedAt *int64 `json:"submitted_at"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// RegistrationDocument is one uploaded file of a dossier.
type RegistrationDocument struct {
	ID             int64  `json:"id"`
	RegistrationID int64  `json:"registration_id"`
	DocType        string `json:"doc_type"`
	FilePath       string `json:"file_path"`
	OriginalName   string `json:"original_name"`
	UploadedAt     int64  `json:"uploaded_at"`
}

// RegistrationDetail is a dossier together with the documents uploaded for it.
type RegistrationDetail struct {
	Registration
	Documents []RegistrationDocument `json:"documents"`
}

// Step1Fields are the business and contact fields of the first wizard step.
type Step1Fields struct {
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
}

// Step2Fields are the owner fields of the second step; the uploaded documents
// live in registration_documents and are written by SaveDocument.
type Step2Fields struct {
	OwnerName         string
	OwnerNationalCode string
}

// Step3Fields locate the main warehouse the supplier ships from.
type Step3Fields struct {
	Province      string
	City          string
	Address       string
	WarehouseName string
	PostalCode    string
	Latitude      float64
	Longitude     float64
}

// registrationColumns is shared by every read so the scan order stays in sync
// with the SELECT.
const registrationColumns = `id, user_id, status,
	legal_name, business_type, national_id, economic_code, chamber_reg_no,
	activity_field, representative_name, representative_role, representative_mobile, landline,
	owner_name, owner_national_code,
	province, city, address, warehouse_name, postal_code, warehouse_lat, warehouse_lng,
	tracking_code, status_reason, reviewed_at, reviewed_by, submitted_at, created_at, updated_at`

// documentColumns is the scan order of the document queries.
const documentColumns = `id, registration_id, doc_type, file_path, original_name, uploaded_at`

// CreateRegistration inserts the draft of a user with its step-1 fields. A
// second call returns the existing dossier instead of a duplicate, because
// user_id is UNIQUE; created reports whether a row was actually written.
func (s *Store) CreateRegistration(ctx context.Context, userID int64, step1 Step1Fields, now int64) (RegistrationDetail, bool, error) {
	const insert = `
		INSERT INTO supplier_registrations (user_id, status,
			legal_name, business_type, national_id, economic_code, chamber_reg_no,
			activity_field, representative_name, representative_role, representative_mobile, landline,
			created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO NOTHING`

	result, err := s.conn.ExecContext(ctx, insert,
		userID, RegistrationDraft,
		step1.LegalName, step1.BusinessType, step1.NationalID, step1.EconomicCode, step1.ChamberRegNo,
		step1.ActivityField, step1.RepresentativeName, step1.RepresentativeRole,
		step1.RepresentativeMobile, step1.Landline,
		now, now,
	)
	if err != nil {
		return RegistrationDetail{}, false, fmt.Errorf("insert registration of user %d: %w", userID, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return RegistrationDetail{}, false, fmt.Errorf("count registration of user %d: %w", userID, err)
	}

	registration, err := s.registrationByUser(ctx, userID)
	if err != nil {
		return RegistrationDetail{}, false, err
	}

	detail, err := s.withDocuments(ctx, registration)
	if err != nil {
		return RegistrationDetail{}, false, err
	}

	return detail, affected == 1, nil
}

// RegistrationByUser returns the dossier of one account with its documents, or
// ErrNotFound when the account never started a registration.
func (s *Store) RegistrationByUser(ctx context.Context, userID int64) (RegistrationDetail, error) {
	registration, err := s.registrationByUser(ctx, userID)
	if err != nil {
		return RegistrationDetail{}, err
	}

	return s.withDocuments(ctx, registration)
}

// Registration returns one dossier with its documents, or ErrNotFound when the
// id is unknown.
func (s *Store) Registration(ctx context.Context, id int64) (RegistrationDetail, error) {
	query := "SELECT " + registrationColumns + " FROM supplier_registrations WHERE id = ?"

	registration, err := scanRegistration(s.conn.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return RegistrationDetail{}, ErrNotFound
	}
	if err != nil {
		return RegistrationDetail{}, fmt.Errorf("query registration %d: %w", id, err)
	}

	detail, err := s.withDocuments(ctx, registration)
	if err != nil {
		return RegistrationDetail{}, err
	}

	return detail, nil
}

// SellerIDByLegalName resolves the seller account behind a supplier name: the
// catalogue stores the supplier of a product as a plain name, and the dossier of
// a seller account carries the same legal name (POST /api/seller/products
// publishes its rows with registration.LegalName). The reverse lookup keeps that
// by-name link so a buyer thread opened from a product can be attached to the
// seller that owns the storefront. A name without a seller dossier answers
// ErrNotFound; the seller role is checked on the account, not on the status of
// the dossier.
func (s *Store) SellerIDByLegalName(ctx context.Context, legalName string) (int64, error) {
	const query = `
		SELECT registrations.user_id
		FROM supplier_registrations AS registrations
		JOIN users ON users.id = registrations.user_id
		WHERE users.role = 'seller' AND registrations.legal_name = ?
		ORDER BY registrations.id
		LIMIT 1`

	var userID int64
	err := s.conn.QueryRowContext(ctx, query, legalName).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("query seller of supplier %q: %w", legalName, err)
	}

	return userID, nil
}

// UpdateStep1 overwrites the business and representative fields of a dossier.
func (s *Store) UpdateStep1(ctx context.Context, id int64, step1 Step1Fields, now int64) error {
	const query = `
		UPDATE supplier_registrations
		SET legal_name = ?, business_type = ?, national_id = ?, economic_code = ?,
			chamber_reg_no = ?, activity_field = ?, representative_name = ?,
			representative_role = ?, representative_mobile = ?, landline = ?, updated_at = ?
		WHERE id = ?`

	_, err := s.conn.ExecContext(ctx, query,
		step1.LegalName, step1.BusinessType, step1.NationalID, step1.EconomicCode, step1.ChamberRegNo,
		step1.ActivityField, step1.RepresentativeName, step1.RepresentativeRole,
		step1.RepresentativeMobile, step1.Landline,
		now, id,
	)
	if err != nil {
		return fmt.Errorf("update step 1 of registration %d: %w", id, err)
	}

	return nil
}

// UpdateStep2 overwrites the owner fields of a dossier.
func (s *Store) UpdateStep2(ctx context.Context, id int64, step2 Step2Fields, now int64) error {
	const query = `
		UPDATE supplier_registrations
		SET owner_name = ?, owner_national_code = ?, updated_at = ?
		WHERE id = ?`

	_, err := s.conn.ExecContext(ctx, query, step2.OwnerName, step2.OwnerNationalCode, now, id)
	if err != nil {
		return fmt.Errorf("update step 2 of registration %d: %w", id, err)
	}

	return nil
}

// UpdateStep3 overwrites the warehouse address and coordinates of a dossier.
func (s *Store) UpdateStep3(ctx context.Context, id int64, step3 Step3Fields, now int64) error {
	const query = `
		UPDATE supplier_registrations
		SET province = ?, city = ?, address = ?, warehouse_name = ?, postal_code = ?,
			warehouse_lat = ?, warehouse_lng = ?, updated_at = ?
		WHERE id = ?`

	_, err := s.conn.ExecContext(ctx, query,
		step3.Province, step3.City, step3.Address, step3.WarehouseName, step3.PostalCode,
		step3.Latitude, step3.Longitude,
		now, id,
	)
	if err != nil {
		return fmt.Errorf("update step 3 of registration %d: %w", id, err)
	}

	return nil
}

// SaveDocument stores one uploaded document. A second upload in the same slot
// replaces the previous row; the returned previous path is the file the caller
// may now delete.
func (s *Store) SaveDocument(ctx context.Context, registrationID int64, docType, filePath, originalName string, now int64) (RegistrationDocument, string, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return RegistrationDocument{}, "", fmt.Errorf("begin document transaction: %w", err)
	}
	defer tx.Rollback()

	const find = `
		SELECT file_path
		FROM registration_documents
		WHERE registration_id = ? AND doc_type = ?
		ORDER BY id DESC
		LIMIT 1`

	var previous string
	err = tx.QueryRowContext(ctx, find, registrationID, docType).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RegistrationDocument{}, "", fmt.Errorf("query document %q: %w", docType, err)
	}

	const remove = `DELETE FROM registration_documents WHERE registration_id = ? AND doc_type = ?`
	if _, err := tx.ExecContext(ctx, remove, registrationID, docType); err != nil {
		return RegistrationDocument{}, "", fmt.Errorf("replace document %q: %w", docType, err)
	}

	const insert = `
		INSERT INTO registration_documents (registration_id, doc_type, file_path, original_name, uploaded_at)
		VALUES (?, ?, ?, ?, ?)`

	result, err := tx.ExecContext(ctx, insert, registrationID, docType, filePath, originalName, now)
	if err != nil {
		return RegistrationDocument{}, "", fmt.Errorf("insert document %q: %w", docType, err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return RegistrationDocument{}, "", fmt.Errorf("read id of document %q: %w", docType, err)
	}

	if err := tx.Commit(); err != nil {
		return RegistrationDocument{}, "", fmt.Errorf("commit document transaction: %w", err)
	}

	document := RegistrationDocument{
		ID:             id,
		RegistrationID: registrationID,
		DocType:        docType,
		FilePath:       filePath,
		OriginalName:   originalName,
		UploadedAt:     now,
	}

	return document, previous, nil
}

// SubmitRegistration moves a draft to submitted, stamps submitted_at and stores
// the tracking code derived from the row id. The status guard makes the
// transition idempotent-unfriendly on purpose: submitted reports whether the row
// was still a draft.
func (s *Store) SubmitRegistration(ctx context.Context, id, now int64) (bool, error) {
	const query = `
		UPDATE supplier_registrations
		SET status = ?, tracking_code = ?, submitted_at = ?, updated_at = ?
		WHERE id = ? AND status = ?`

	result, err := s.conn.ExecContext(ctx, query,
		RegistrationSubmitted, TrackingCode(id), now, now, id, RegistrationDraft,
	)
	if err != nil {
		return false, fmt.Errorf("submit registration %d: %w", id, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count submitted registration %d: %w", id, err)
	}

	return affected == 1, nil
}

// registrationByUser loads the dossier row of an account without documents.
func (s *Store) registrationByUser(ctx context.Context, userID int64) (Registration, error) {
	query := "SELECT " + registrationColumns + " FROM supplier_registrations WHERE user_id = ?"

	registration, err := scanRegistration(s.conn.QueryRowContext(ctx, query, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Registration{}, ErrNotFound
	}
	if err != nil {
		return Registration{}, fmt.Errorf("query registration of user %d: %w", userID, err)
	}

	return registration, nil
}

// withDocuments attaches the uploaded documents to a dossier.
func (s *Store) withDocuments(ctx context.Context, registration Registration) (RegistrationDetail, error) {
	documents, err := s.documents(ctx, registration.ID)
	if err != nil {
		return RegistrationDetail{}, err
	}

	return RegistrationDetail{Registration: registration, Documents: documents}, nil
}

// documents returns every document of a dossier in upload order.
func (s *Store) documents(ctx context.Context, registrationID int64) ([]RegistrationDocument, error) {
	query := "SELECT " + documentColumns + " FROM registration_documents WHERE registration_id = ? ORDER BY id"

	rows, err := s.conn.QueryContext(ctx, query, registrationID)
	if err != nil {
		return nil, fmt.Errorf("query documents of registration %d: %w", registrationID, err)
	}
	defer rows.Close()

	documents := make([]RegistrationDocument, 0, 2)
	for rows.Next() {
		var document RegistrationDocument
		err := rows.Scan(
			&document.ID, &document.RegistrationID, &document.DocType,
			&document.FilePath, &document.OriginalName, &document.UploadedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("scan document of registration %d: %w", registrationID, err)
		}
		documents = append(documents, document)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate documents of registration %d: %w", registrationID, err)
	}

	return documents, nil
}

// scanRegistration reads one row selected with registrationColumns; the
// nullable step-3 and submission columns become pointers.
func scanRegistration(row interface{ Scan(...any) error }) (Registration, error) {
	var (
		registration Registration
		latitude     sql.NullFloat64
		longitude    sql.NullFloat64
		reviewedAt   sql.NullInt64
		reviewedBy   sql.NullInt64
		submittedAt  sql.NullInt64
	)

	err := row.Scan(
		&registration.ID, &registration.UserID, &registration.Status,
		&registration.LegalName, &registration.BusinessType, &registration.NationalID,
		&registration.EconomicCode, &registration.ChamberRegNo, &registration.ActivityField,
		&registration.RepresentativeName, &registration.RepresentativeRole,
		&registration.RepresentativeMobile, &registration.Landline,
		&registration.OwnerName, &registration.OwnerNationalCode,
		&registration.Province, &registration.City, &registration.Address,
		&registration.WarehouseName, &registration.PostalCode,
		&latitude, &longitude,
		&registration.TrackingCode,
		&registration.StatusReason, &reviewedAt, &reviewedBy,
		&submittedAt, &registration.CreatedAt, &registration.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Registration{}, err
		}
		return Registration{}, fmt.Errorf("scan registration: %w", err)
	}

	if latitude.Valid {
		registration.WarehouseLat = &latitude.Float64
	}
	if longitude.Valid {
		registration.WarehouseLng = &longitude.Float64
	}
	if reviewedAt.Valid {
		registration.ReviewedAt = &reviewedAt.Int64
	}
	if reviewedBy.Valid {
		registration.ReviewedBy = &reviewedBy.Int64
	}
	if submittedAt.Valid {
		registration.SubmittedAt = &submittedAt.Int64
	}

	return registration, nil
}
