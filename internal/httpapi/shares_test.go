package httpapi

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func TestReleaseShareAccess(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db, dir: filepath.Join(dir, "artifacts"), origin: "https://dispatcher.example.test", master: randomBytes(32)}
	h := a.routes(dir)
	if _, err := db.CreateProject(ctx, store.Project{Slug: "voyage", Name: "Voyage", Target: "kindle-voyage"}); err != nil {
		t.Fatal(err)
	}
	artifact := "released file"
	digest := hex.EncodeToString(digestToken(artifact))
	if err := os.WriteFile(filepath.Join(a.dir, digest), []byte(artifact), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	v := store.Release{Project: "voyage", Tag: "v1.2.3", Build: 1002003, Digest: digest, Size: int64(len(artifact)), Published: &now}
	if _, err := db.CreateRelease(ctx, v); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateRelease(ctx, store.Release{Project: v.Project, Tag: "v1.2.4", Build: v.Build + 1}); err != nil {
		t.Fatal(err)
	}
	session, err := createSession(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	const adminPath = "/api/admin/projects/voyage/releases/v1.2.3/shares"
	call := func(method, path, body string, admin bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if admin {
			r.AddCookie(&http.Cookie{Name: a.sessionCookieName(), Value: session})
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", a.origin)
		} else if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got HTTP %d, want %d", method, w.Code, status)
		}
		return w
	}
	type shareResult struct {
		ID, URL, Status string
		Protected       bool
	}
	create := func(body string) shareResult {
		t.Helper()
		var share shareResult
		w := call(http.MethodPost, adminPath, body, true, 201)
		if err := json.Unmarshal(w.Body.Bytes(), &share); err != nil || share.Status != "active" || share.URL == "" {
			t.Fatal("expected an active share URL")
		}
		return share
	}
	download := func(method, path, body string) {
		t.Helper()
		w := call(method, path, body, false, 200)
		if w.Body.String() != artifact || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") ||
			w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("expected a non-cacheable copy of the published artifact")
		}
	}

	call(http.MethodGet, adminPath, "", false, 401)
	call(http.MethodPost, adminPath, "{}", false, 403)
	call(http.MethodPost, adminPath, `{"expires":1}`, true, 400)
	call(http.MethodPost, adminPath, `{"code":"123"}`, true, 400)
	call(http.MethodPost, strings.Replace(adminPath, "v1.2.3", "v1.2.4", 1), "{}", true, 409)

	open := create("{}")
	publicPath := strings.TrimPrefix(open.URL, a.origin)
	call(http.MethodGet, publicPath, "", false, 200)
	call(http.MethodHead, publicPath+"/download", "", false, 200)
	before, err := db.Release(ctx, v.Project, v.Tag)
	if err != nil || before.LastDownloadedAt != nil {
		t.Fatal("viewing the share or requesting headers should not count as downloading")
	}
	download(http.MethodGet, publicPath+"/download", "")
	after, err := db.Release(ctx, v.Project, v.Tag)
	if err != nil || after.LastDownloadedAt == nil || *after.LastDownloadedAt < now {
		t.Fatal("share download should update the release timestamp")
	}
	call(http.MethodGet, publicPath+"x/download", "", false, 404)
	call(http.MethodGet, "/api/v1/projects/voyage/releases/1002003/artifact", "", false, 401)

	const code = "Code123"
	protected := create(`{"code":"` + code + `"}`)
	if !protected.Protected {
		t.Fatal("share must require a code")
	}
	protectedPath := strings.TrimPrefix(protected.URL, a.origin)
	page := call(http.MethodGet, protectedPath, "", false, 200)
	if strings.Contains(page.Body.String(), code) || !strings.Contains(page.Body.String(), `name="code"`) {
		t.Fatal("expected an empty code form")
	}
	call(http.MethodGet, protectedPath+"/download?code="+code, "", false, 403)
	call(http.MethodPost, protectedPath+"/download?code="+code, "", false, 403)
	call(http.MethodPost, protectedPath+"/download", "code=wrong1", false, 403)
	for range maxAuthAttempts + 1 {
		download(http.MethodPost, protectedPath+"/download", url.Values{"code": {code}}.Encode())
	}
	for attempt := 2; attempt < maxAuthAttempts; attempt++ {
		call(http.MethodPost, protectedPath+"/download", "code=wrong1", false, 403)
	}
	call(http.MethodPost, protectedPath+"/download", "code="+code, false, 429)

	list := call(http.MethodGet, adminPath, "", true, 200)
	if strings.Contains(list.Body.String(), code) || !strings.Contains(list.Body.String(), protected.URL) {
		t.Fatal("admin can recover the link but not the extraction code")
	}
	call(http.MethodDelete, adminPath+"/"+open.ID, "", true, 204)
	call(http.MethodDelete, adminPath+"/"+open.ID, "", true, 204)
	call(http.MethodGet, publicPath+"/download", "", false, 404)

	expired := now - 1
	stale := store.ReleaseShare{ID: newToken(), Project: v.Project, Tag: v.Tag, Created: expired, Expires: &expired}
	if err := db.CreateReleaseShare(ctx, stale); err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, sharePath+a.shareToken(stale.ID)+"/download", "", false, 404)

	v.Withdrawn = &now
	if err := db.Withdraw(ctx, v); err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, protectedPath, "", false, 404)
	call(http.MethodPost, protectedPath+"/download", "code="+code, false, 404)
	call(http.MethodPost, adminPath, "{}", true, 409)
}
