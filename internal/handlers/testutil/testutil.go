package testutil

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	authhandler "omderah-backend/internal/handlers/auth"
	"omderah-backend/internal/handlers/common"
	"omderah-backend/internal/handlers/router"
	"os"
	"path/filepath"
	"testing"
	"time"

	"omderah-backend/internal/auth"
	"omderah-backend/internal/db"
	"omderah-backend/internal/email"
	"omderah-backend/internal/sms"
)

// The seeded development accounts of internal/db. Both are created by the
// seeder on every fresh database, so their endpoints return the seeded rows.
const (
	SeedBuyerPhone  = "09120000000"
	SeedSellerPhone = "09121111111"
)

// TestServer is one handler set over a private database and upload directory.
// Every test builds its own, so no test ever sees another test's rows.
type TestServer struct {
	t            *testing.T
	Server       *common.Server
	Handler      http.Handler
	SMSConsole   *sms.ConsoleAdapter
	EmailConsole *email.ConsoleAdapter
	phones       int
}

// NewTestServer opens a fresh database in t.TempDir() and serves the real
// routing table over it. The paths come from the same environment variables
// run() reads, so a test never touches backend/omderah.db or backend/uploads.
func NewTestServer(t *testing.T) *TestServer {
	t.Helper()

	t.Setenv("OMDERAH_DB", filepath.Join(t.TempDir(), "omderah.db"))
	t.Setenv("OMDERAH_UPLOAD_DIR", filepath.Join(t.TempDir(), "uploads"))
	t.Setenv("JWT_SECRET", auth.DevSecret)

	store, err := db.Open(os.Getenv("OMDERAH_DB"))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	// Cleanups run last in, first out: closing here releases the WAL and the
	// SHM file before t.TempDir() removes the directory.
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})

	uploadDir := os.Getenv("OMDERAH_UPLOAD_DIR")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		t.Fatalf("create test upload directory: %v", err)
	}

	smsConsole := sms.NewConsoleAdapter()
	emailConsole := email.NewConsoleAdapter()

	api := &common.Server{
		Store:      store,
		Tokens:     auth.NewTokens(os.Getenv("JWT_SECRET"), authhandler.TokenTTL),
		SMS:        sms.NewService(smsConsole),
		Email:      email.NewService(emailConsole),
		AppBaseURL: common.AllowedOrigin,
		UploadDir:  uploadDir,
	}

	return &TestServer{
		t:            t,
		Server:       api,
		Handler:      common.WithCORS(router.NewMux(api)),
		SMSConsole:   smsConsole,
		EmailConsole: emailConsole,
	}
}

// uploads is the private upload directory of the test server.
func (ts *TestServer) Uploads() string {
	return ts.Server.UploadDir
}

// TestSession is one logged-in account: its token and the account itself.
type TestSession struct {
	Token string
	User  authhandler.UserResponse
}

// login runs the real OTP round trip: send-otp hands the code back as dev_code
// and verify-otp exchanges it for a token.
func (ts *TestServer) Login(phone, role string) TestSession {
	ts.t.Helper()

	sent := ts.Do(http.MethodPost, "/api/auth/send-otp", "", authhandler.SendOTPRequest{Phone: phone, Role: role}).
		RequireStatus(ts.t, http.StatusOK)

	var otp authhandler.SendOTPResponse
	sent.Decode(ts.t, &otp)

	verified := ts.Do(http.MethodPost, "/api/auth/verify-otp", "", authhandler.VerifyOTPRequest{Phone: phone, Code: otp.DevCode}).
		RequireStatus(ts.t, http.StatusOK)

	var answer authhandler.AuthResponse
	verified.Decode(ts.t, &answer)

	return TestSession{Token: answer.Token, User: answer.User}
}

// FreshBuyer creates and logs in a new buyer account.
func (ts *TestServer) FreshBuyer() TestSession {
	ts.t.Helper()

	ts.phones++
	return ts.Login(fmt.Sprintf("0913%07d", ts.phones), auth.RoleBuyer)
}

// FreshSeller creates and logs in a new seller account. The account has no
// supplier dossier, like a seller that has not started the wizard.
func (ts *TestServer) FreshSeller() TestSession {
	ts.t.Helper()

	ts.phones++
	return ts.Login(fmt.Sprintf("0913%07d", ts.phones), auth.RoleSeller)
}

// FreshAdmin seeds and logs in a new admin account for RBAC tests.
func (ts *TestServer) FreshAdmin() TestSession {
	ts.t.Helper()

	ts.phones++
	rawPhone := fmt.Sprintf("0919%07d", ts.phones)
	phone, ok := auth.NormalizePhone(rawPhone)
	if !ok {
		ts.t.Fatalf("normalize admin phone %q", rawPhone)
	}

	const adminPass = "AdminPass123"
	hash, err := auth.HashPassword(adminPass)
	if err != nil {
		ts.t.Fatalf("hash admin password: %v", err)
	}

	user, err := ts.Server.Store.EnsureAdminUser(ts.t.Context(), phone, hash, time.Now().Unix())
	if err != nil {
		ts.t.Fatalf("seed admin user: %v", err)
	}

	var resp authhandler.AuthResponse
	ts.Do(http.MethodPost, "/api/auth/login", "", authhandler.PasswordLoginRequest{
		Phone:    rawPhone,
		Password: adminPass,
	}).RequireStatus(ts.t, http.StatusOK).Decode(ts.t, &resp)

	if resp.User.ID != user.ID || resp.User.Role != auth.RoleAdmin {
		ts.t.Fatalf("unexpected admin login response: %+v", resp.User)
	}

	return TestSession{Token: resp.Token, User: resp.User}
}

// SeedBuyerSession logs the seeded dev buyer in; it owns the seeded buy requests
// and orders.
func (ts *TestServer) SeedBuyerSession() TestSession {
	ts.t.Helper()

	return ts.Login(SeedBuyerPhone, auth.RoleBuyer)
}

// SeedSellerSession logs the seeded dev seller in; it owns the seeded
// negotiations and the submitted supplier dossier.
func (ts *TestServer) SeedSellerSession() TestSession {
	ts.t.Helper()

	return ts.Login(SeedSellerPhone, auth.RoleSeller)
}

// HTTPResponse is one answer of the test server.
type HTTPResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// do performs one JSON request against the test server.
func (ts *TestServer) Do(method, path, Token string, body any) HTTPResponse {
	ts.t.Helper()

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			ts.t.Fatalf("encode %s %s body: %v", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}

	request := httptest.NewRequest(method, path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if Token != "" {
		request.Header.Set("Authorization", "Bearer "+Token)
	}

	return ts.Serve(request)
}

// uploadDocument posts one document through the multipart route. An empty
// docType leaves the form field out and an empty fileName the file part.
func (ts *TestServer) uploadDocument(registrationID int64, token, docType, fileName string, content []byte) HTTPResponse {
	ts.t.Helper()

	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)

	if docType != "" {
		if err := writer.WriteField("doc_type", docType); err != nil {
			ts.t.Fatalf("write doc_type field: %v", err)
		}
	}
	if fileName != "" {
		part, err := writer.CreateFormFile("file", fileName)
		if err != nil {
			ts.t.Fatalf("create file part: %v", err)
		}
		if _, err := part.Write(content); err != nil {
			ts.t.Fatalf("write file part: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		ts.t.Fatalf("close multipart body: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/api/supplier-registrations/%d/documents", registrationID),
		bytes.NewReader(buffer.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return ts.Serve(request)
}

// Serve runs one prepared request through the handler chain.
func (ts *TestServer) Serve(request *http.Request) HTTPResponse {
	recorder := httptest.NewRecorder()
	ts.Handler.ServeHTTP(recorder, request)

	return HTTPResponse{Status: recorder.Code, Header: recorder.Header(), Body: recorder.Body.Bytes()}
}

// UploadDocument uploads a single document to a supplier registration.
func (ts *TestServer) UploadDocument(registrationID int64, token, docType, fileName string, content []byte) HTTPResponse {
	return ts.uploadDocument(registrationID, token, docType, fileName, content)
}

// UploadBothDocuments uploads the two mandatory slots of the wizard.
func (ts *TestServer) UploadBothDocuments(t *testing.T, registrationID int64, Token string) {
	t.Helper()

	pngHeader := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15c4")
	for _, docType := range []string{db.DocTypeBusinessLicense, db.DocTypeNationalIDCard} {
		ts.UploadDocument(registrationID, Token, docType, docType+".png", pngHeader).
			RequireStatus(t, http.StatusCreated)
	}
}

// RequireStatus fails the test unless the answer carries want.
func (r HTTPResponse) RequireStatus(t *testing.T, want int) HTTPResponse {
	t.Helper()

	if r.Status != want {
		t.Fatalf("status = %d, want %d (body: %s)", r.Status, want, r.Body)
	}

	return r
}

// Decode reads the answer body into target.
func (r HTTPResponse) Decode(t *testing.T, target any) {
	t.Helper()

	if err := json.Unmarshal(r.Body, target); err != nil {
		t.Fatalf("Decode body %s: %v", r.Body, err)
	}
}

// ErrorMessage reads the {"error":"…"} shape of writeError.
func (r HTTPResponse) ErrorMessage(t *testing.T) string {
	t.Helper()

	var payload struct {
		Error string `json:"error"`
	}
	r.Decode(t, &payload)

	return payload.Error
}

// FieldErrors reads the fields object of writeValidation and checks the error
// code that goes with it.
func (r HTTPResponse) FieldErrors(t *testing.T) map[string]string {
	t.Helper()

	var payload struct {
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	r.Decode(t, &payload)

	if payload.Error != "validation failed" {
		t.Fatalf("error = %q, want %q (body: %s)", payload.Error, "validation failed", r.Body)
	}

	return payload.Fields
}

// ListEnvelope is the pagination envelope every list endpoint shares.
type ListEnvelope[T any] struct {
	Items      []T `json:"items"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	TotalPages int `json:"total_pages"`
}

func DecodeList[T any](t *testing.T, response HTTPResponse) ListEnvelope[T] {
	t.Helper()

	var envelope ListEnvelope[T]
	response.Decode(t, &envelope)

	return envelope
}

// QueryPath appends the encoded query values to a path.
func QueryPath(path string, values url.Values) string {
	if len(values) == 0 {
		return path
	}

	return path + "?" + values.Encode()
}

// RequireEqual fails the test unless got equals want.
func RequireEqual[T comparable](t *testing.T, name string, got, want T) {
	t.Helper()

	if got != want {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

// wrongCode flips the last digit of a dev code, so a test always guesses a code
// the server did not issue.
func wrongCode(code string) string {
	if code == "" {
		return "0000"
	}

	last := code[len(code)-1]
	replacement := byte('0')
	if last == '0' {
		replacement = '1'
	}

	return code[:len(code)-1] + string(replacement)
}
