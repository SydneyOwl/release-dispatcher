package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func TestDraftArtifactsAreRemovedWhenNoLongerReferenced(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db, dir: filepath.Join(dir, "artifacts"), origin: "https://dispatcher.example.test", master: randomBytes(32), uploadSlots: make(chan struct{}, 1)}
	h := a.routes(dir)
	if _, err := db.CreateProject(ctx, store.Project{Slug: "desk", Name: "Desk", Target: "linux-x64", Created: 1}); err != nil {
		t.Fatal(err)
	}
	session, err := createSession(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	type draft struct {
		SHA256        string `json:"sha256"`
		DraftRevision string `json:"draftRevision"`
	}
	call := func(method, path, contentType, body string, headers map[string]string, status int) draft {
		t.Helper()
		r := httptest.NewRequest(method, "/api/admin/projects/desk/releases"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: a.sessionCookieName(), Value: session})
		r.Header.Set("Origin", a.origin)
		r.Header.Set("Content-Type", contentType)
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
		var v draft
		if w.Body.Len() > 0 {
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
		}
		return v
	}
	create := func(tag string) draft {
		t.Helper()
		return call("POST", "", "application/json", `{"tag":"`+tag+`"}`, nil, 201)
	}
	upload := func(tag string, current draft, content string) draft {
		t.Helper()
		return call("PUT", "/"+tag+"/artifact", "application/octet-stream", content,
			map[string]string{"If-Match": strconv.Quote(current.SHA256), "X-Draft-Revision": current.DraftRevision}, 200)
	}
	remove := func(tag string, current draft) {
		t.Helper()
		call("DELETE", "/"+tag, "application/json", `{"draftRevision":"`+current.DraftRevision+`"}`, nil, 204)
	}
	stored := func(content string) bool {
		t.Helper()
		sum := sha256.Sum256([]byte(content))
		_, err := os.Stat(filepath.Join(a.dir, hex.EncodeToString(sum[:])))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return err == nil
	}

	first := upload("v1.0.0", create("v1.0.0"), "first")
	shared := upload("v1.0.1", create("v1.0.1"), "first")
	first = upload("v1.0.0", first, "second")
	if !stored("first") || !stored("second") {
		t.Fatal("a replaced artifact must stay while another draft references it")
	}
	first = upload("v1.0.0", first, "third")
	if stored("second") || !stored("third") {
		t.Fatal("replacing a draft artifact must remove the unreferenced previous file")
	}
	remove("v1.0.1", shared)
	if stored("first") {
		t.Fatal("deleting the last draft that references an artifact must remove the file")
	}
	remove("v1.0.0", first)
	if stored("third") {
		t.Fatal("deleting a draft must remove its unreferenced artifact")
	}
}
