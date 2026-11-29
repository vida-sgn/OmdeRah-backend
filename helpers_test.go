package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	seedBuyerPhone  = "09120000000"
	seedSellerPhone = "09121111111"
)

// testServer is one handler set over a private database and upload directory.
// Every test builds its own, so no test ever sees another test's rows.
type testServer struct {
	t            *testing.T
	server       *server
	handler      http.Handler
	smsConsole   *sms.ConsoleAdapter
	emailConsole *email.ConsoleAdapter
	phones       int
}

// newTestServer opens a fresh database in t.TempDir() and serves the real
// routing table over it. The paths come from the same environment variables
// run() reads, so a test never touches backend/omderah.db or backend/uploads.
func newTestServer(t *testing.T) *testServer {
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

	api := &server{
		store:      store,
		tokens:     auth.NewTokens(os.Getenv("JWT_SECRET"), tokenTTL),
		sms:        sms.NewService(smsConsole),
		email:      email.NewService(emailConsole),
		appBaseURL: allowedOrigin,
		uploadDir:  uploadDir,
	}

	return &testServer{
		t:            t,
		server:       api,
		handler:      withCORS(api.routes()),
		smsConsole:   smsConsole,
		emailConsole: emailConsole,
	}
}

// uploads is the private upload directory of the test server.
func (ts *testServer) uploads() string {
	return ts.server.uploadDir
}

// testSession is one logged-in account: its token and the account itself.
type testSession struct {
	token string
	user  userResponse
}

// login runs the real OTP round trip: send-otp hands the code back as dev_code
// and verify-otp exchanges it for a token.
func (ts *testServer) login(phone, role string) testSession {
	ts.t.Helper()

	sent := ts.do(http.MethodPost, "/api/auth/send-otp", "", sendOTPRequest{Phone: phone, Role: role}).
		requireStatus(ts.t, http.StatusOK)

	var otp sendOTPResponse
	sent.decode(ts.t, &otp)

	verified := ts.do(http.MethodPost, "/api/auth/verify-otp", "", verifyOTPRequest{Phone: phone, Code: otp.DevCode}).
		requireStatus(ts.t, http.StatusOK)

	var answer authResponse
	verified.decode(ts.t, &answer)

	return testSession{token: answer.Token, user: answer.User}
}

// freshBuyer creates and logs in a new buyer account.
func (ts *testServer) freshBuyer() testSession {
	ts.t.Helper()

	ts.phones++
	return ts.login(fmt.Sprintf("0913%07d", ts.phones), auth.RoleBuyer)
}

// freshSeller creates and logs in a new seller account. The account has no
// supplier dossier, like a seller that has not started the wizard.
func (ts *testServer) freshSeller() testSession {
	ts.t.Helper()

	ts.phones++
	return ts.login(fmt.Sprintf("0913%07d", ts.phones), auth.RoleSeller)
}

// freshAdmin seeds and logs in a new admin account for RBAC tests.
func (ts *testServer) freshAdmin() testSession {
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

	user, err := ts.server.store.EnsureAdminUser(ts.t.Context(), phone, hash, time.Now().Unix())
	if err != nil {
		ts.t.Fatalf("seed admin user: %v", err)
	}

	var resp authResponse
	ts.do(http.MethodPost, "/api/auth/login", "", passwordLoginRequest{
		Phone:    rawPhone,
		Password: adminPass,
	}).requireStatus(ts.t, http.StatusOK).decode(ts.t, &resp)

	if resp.User.ID != user.ID || resp.User.Role != auth.RoleAdmin {
		ts.t.Fatalf("unexpected admin login response: %+v", resp.User)
	}

	return testSession{token: resp.Token, user: resp.User}
}

// seedBuyerSession logs the seeded dev buyer in; it owns the seeded buy requests
// and orders.
func (ts *testServer) seedBuyerSession() testSession {
	ts.t.Helper()

	return ts.login(seedBuyerPhone, auth.RoleBuyer)
}

// seedSellerSession logs the seeded dev seller in; it owns the seeded
// negotiations and the submitted supplier dossier.
func (ts *testServer) seedSellerSession() testSession {
	ts.t.Helper()

	return ts.login(seedSellerPhone, auth.RoleSeller)
}

// httpResponse is one answer of the test server.
type httpResponse struct {
	status int
	header http.Header
	body   []byte
}

// do performs one JSON request against the test server.
func (ts *testServer) do(method, path, token string, body any) httpResponse {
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
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return ts.serve(request)
}

// uploadDocument posts one document through the multipart route. An empty
// docType leaves the form field out and an empty fileName the file part.
func (ts *testServer) uploadDocument(registrationID int64, token, docType, fileName string, content []byte) httpResponse {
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

	return ts.serve(request)
}

// serve runs one prepared request through the handler chain.
func (ts *testServer) serve(request *http.Request) httpResponse {
	recorder := httptest.NewRecorder()
	ts.handler.ServeHTTP(recorder, request)

	return httpResponse{status: recorder.Code, header: recorder.Header(), body: recorder.Body.Bytes()}
}

// requireStatus fails the test unless the answer carries want.
func (r httpResponse) requireStatus(t *testing.T, want int) httpResponse {
	t.Helper()

	if r.status != want {
		t.Fatalf("status = %d, want %d (body: %s)", r.status, want, r.body)
	}

	return r
}

// decode reads the answer body into target.
func (r httpResponse) decode(t *testing.T, target any) {
	t.Helper()

	if err := json.Unmarshal(r.body, target); err != nil {
		t.Fatalf("decode body %s: %v", r.body, err)
	}
}

// errorMessage reads the {"error":"…"} shape of writeError.
func (r httpResponse) errorMessage(t *testing.T) string {
	t.Helper()

	var payload struct {
		Error string `json:"error"`
	}
	r.decode(t, &payload)

	return payload.Error
}

// fieldErrors reads the fields object of writeValidation and checks the error
// code that goes with it.
func (r httpResponse) fieldErrors(t *testing.T) map[string]string {
	t.Helper()

	var payload struct {
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	r.decode(t, &payload)

	if payload.Error != "validation failed" {
		t.Fatalf("error = %q, want %q (body: %s)", payload.Error, "validation failed", r.body)
	}

	return payload.Fields
}

// listEnvelope is the pagination envelope every list endpoint shares.
type listEnvelope[T any] struct {
	Items      []T `json:"items"`
	Total      int `json:"total"`
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	TotalPages int `json:"total_pages"`
}

func decodeList[T any](t *testing.T, response httpResponse) listEnvelope[T] {
	t.Helper()

	var envelope listEnvelope[T]
	response.decode(t, &envelope)

	return envelope
}

// queryPath appends the encoded query values to a path.
func queryPath(path string, values url.Values) string {
	if len(values) == 0 {
		return path
	}

	return path + "?" + values.Encode()
}

// requireEqual fails the test unless got equals want.
func requireEqual[T comparable](t *testing.T, name string, got, want T) {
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
