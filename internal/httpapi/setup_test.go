package httpapi

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func TestAdministratorSetupRequiresFreshCodeAndCanOnlyRunOnce(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db, master: randomBytes(32), origin: "https://updates.example.test", authSlots: make(chan struct{}, 2)}
	handler := a.routes(t.TempDir())
	request := func(method, path, code, origin string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		input := map[string]string{"password": "test-only long password", "code": code}
		if path == "/api/admin/setup" || path == "/api/admin/login" {
			input["username"] = "test-admin"
		}
		body, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	assertRequired := func(want bool) {
		t.Helper()
		w := request("GET", "/api/admin/setup", "", "")
		var result struct{ Required bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Required != want {
			t.Fatalf("unexpected setup status, wanted required=%v", want)
		}
	}
	assertRequired(true)

	expired, err := PrepareSetupCode(ctx, db, time.Now().Add(-setupCodeLifetime))
	if err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "/api/admin/setup", expired, a.origin); w.Code != 401 {
		t.Fatalf("expired code was not rejected: %d", w.Code)
	}
	current, err := PrepareSetupCode(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "/api/admin/setup", current, "https://other.example.test"); w.Code != 403 {
		t.Fatalf("cross-origin setup was not rejected: %d", w.Code)
	}
	replacement, err := PrepareSetupCode(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "/api/admin/setup", current, a.origin); w.Code != 401 {
		t.Fatalf("rotated code was not rejected: %d", w.Code)
	}

	var results [2]*httptest.ResponseRecorder
	var attempts sync.WaitGroup
	for i := range results {
		attempts.Go(func() {
			results[i] = request("POST", "/api/admin/setup", replacement, a.origin)
		})
	}
	attempts.Wait()
	created, closed := 0, 0
	for _, w := range results {
		switch w.Code {
		case 201:
			created++
			cookies := w.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Name != sessionCookie || !cookies[0].Secure ||
				!cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
				t.Fatal("expected a secure administrator session")
			}
		case 409:
			closed++
		default:
			t.Fatalf("unexpected initialization result: %d", w.Code)
		}
	}
	if created != 1 || closed != 1 {
		t.Fatal("exactly one concurrent setup attempt must succeed")
	}
	assertRequired(false)
	if code, err := PrepareSetupCode(ctx, db, time.Now()); err != nil || code != "" {
		t.Fatal("startup must skip setup code generation after initialization")
	}
	login := request("POST", "/api/admin/login", "", a.origin)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) != 1 {
		t.Fatalf("administrator could not log in: %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	pending := request("POST", "/api/admin/totp/setup", "", a.origin, cookie)
	var authenticator struct{ Secret string }
	if pending.Code != http.StatusOK || json.Unmarshal(pending.Body.Bytes(), &authenticator) != nil {
		t.Fatalf("could not set up TOTP: %d", pending.Code)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(authenticator.Secret)
	if err != nil || len(secret) != 20 {
		t.Fatal("invalid authenticator configuration")
	}
	step := time.Now().Unix() / 30
	if w := request("POST", "/api/admin/totp/enable", otpCode(secret, step), a.origin, cookie); w.Code != http.StatusOK {
		t.Fatalf("could not enable TOTP: %d (%s)", w.Code, w.Body)
	}
	if w := request("POST", "/api/admin/login", "", a.origin); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("TOTP was not required: %d", w.Code)
	}
	code := otpCode(secret, step+1)
	login = request("POST", "/api/admin/login", code, a.origin)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) != 1 {
		t.Fatalf("administrator could not log in with TOTP: %d", login.Code)
	}
	if w := request("POST", "/api/admin/login", code, a.origin); w.Code != http.StatusUnauthorized {
		t.Fatalf("reused TOTP code was not rejected: %d", w.Code)
	}
}

func TestLocalAdminRequiresLocalHostAndOrigin(t *testing.T) {
	const origin = "http://localhost:8088"
	a := &app{origin: origin}
	handler := a.routes(t.TempDir())
	for _, example := range []struct {
		host, origin string
		status       int
	}{
		{"localhost:8088", origin, http.StatusUnsupportedMediaType},
		{"remote.example.test", origin, http.StatusForbidden},
		{"localhost:8088", "http://remote.example.test", http.StatusForbidden},
	} {
		r := httptest.NewRequest(http.MethodPost, origin+"/api/admin/setup", nil)
		r.Host = example.host
		r.Header.Set("Origin", example.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != example.status {
			t.Errorf("host %q and origin %q returned %d, want %d", example.host, example.origin, w.Code, example.status)
		}
	}
	w := httptest.NewRecorder()
	a.setSession(w, "test-session", 60)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name == sessionCookie || cookies[0].Secure ||
		!cookies[0].HttpOnly || cookies[0].Domain != "" || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("local sessions must use a separate, host-only, HttpOnly, SameSite=Strict cookie")
	}
}
