package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func TestLoginRejectsPasswordChangedAfterVerification(t *testing.T) {
	for _, tc := range []struct {
		name string
		totp []byte
	}{
		{"password only", nil},
		{"with TOTP", []byte("sealed TOTP secret")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			a := &app{db: db}
			admin := store.Admin{ID: 1, Username: "admin", PasswordSalt: randomBytes(16), PasswordHash: randomBytes(32), TOTP: tc.totp, LastCounter: -1}
			if err := db.CreateAdmin(ctx, admin); err != nil {
				t.Fatal(err)
			}

			// A password change commits after verification but before the login transaction.
			verified, err := a.account(ctx)
			if err != nil {
				t.Fatal(err)
			}
			changed, err := db.ChangePassword(ctx, verified.hash, randomBytes(16), randomBytes(32))
			if err != nil || !changed {
				t.Fatalf("password change: changed=%v, err=%v", changed, err)
			}
			now := time.Now()
			counter := now.Unix() / 30
			token, err := a.finishLogin(ctx, verified, counter, now)
			var conflict *apiError
			if token != "" || !errors.As(err, &conflict) || conflict.status != http.StatusConflict || conflict.code != "login_changed" {
				t.Fatalf("expected login_changed without a session, got session=%v, err=%v", token != "", err)
			}

			// The rejected login must not consume the one-time code.
			current, err := a.account(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if token, err := a.finishLogin(ctx, current, counter, now); err != nil || token == "" {
				t.Fatalf("login with current credentials failed: %v", err)
			}
		})
	}
}

func TestAdministratorPasswordChangeAndReset(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db, master: randomBytes(32), origin: "https://updates.example.test", authSlots: make(chan struct{}, 2)}
	h := a.routes(t.TempDir())
	const oldPassword, newPassword = "first long password", "second long password"
	salt := randomBytes(16)
	hash, err := derivePassword(oldPassword, salt)
	if err != nil {
		t.Fatal(err)
	}
	secret := randomBytes(20)
	sealed, err := a.seal(secret, "admin-totp")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateAdmin(ctx, store.Admin{ID: 1, Username: "admin", PasswordSalt: salt, PasswordHash: hash, TOTP: sealed, LastCounter: -1}); err != nil {
		t.Fatal(err)
	}
	current, err := createSession(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := createSession(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, session string, input map[string]string, status int) {
		t.Helper()
		body, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", a.origin)
		if session != "" {
			r.AddCookie(&http.Cookie{Name: a.sessionCookieName(), Value: session})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
	}
	valid := func(session string) bool {
		t.Helper()
		ok, err := db.ValidSession(ctx, digestToken(session), time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	code := func() string { return otpCode(secret, time.Now().Unix()/30) }
	change := func(currentPassword, next, otp string) map[string]string {
		return map[string]string{"currentPassword": currentPassword, "newPassword": next, "code": otp}
	}

	call("POST", "/api/admin/password", "", change(oldPassword, newPassword, code()), 401)
	call("POST", "/api/admin/password", current, change(oldPassword, "too short", code()), 400)
	call("POST", "/api/admin/password", current, change("wrong long password", newPassword, code()), 400)
	call("POST", "/api/admin/password", current, change(oldPassword, newPassword, ""), 400)
	call("POST", "/api/admin/password", current, change(oldPassword, newPassword, code()), 204)
	if !valid(current) || valid(other) {
		t.Fatal("a password change must keep the current session and sign out the others")
	}
	login := func(password string, status int) {
		t.Helper()
		// The code from the password change is spent, so wait for the next step when needed.
		otp := otpCode(secret, time.Now().Unix()/30+1)
		call("POST", "/api/admin/login", "", map[string]string{"username": "admin", "password": password, "code": otp}, status)
	}
	login(oldPassword, 401)
	login(newPassword, 200)

	setup, err := ResetAdministrator(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if initialized, err := db.HasAdmin(ctx); err != nil || initialized || valid(current) {
		t.Fatal("reset must remove the administrator and every session")
	}
	call("POST", "/api/admin/setup", "", map[string]string{"username": "admin", "password": newPassword, "code": setup}, 201)
	admin, err := db.Admin(ctx)
	if err != nil || len(admin.TOTP) != 0 {
		t.Fatal("the recreated administrator must start without two-step verification")
	}
}
