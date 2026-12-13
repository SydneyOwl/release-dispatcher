package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const devicePath = "/api/v1/projects/desk/backups"
const adminPath = "/api/admin/projects/desk"
const backupOn = `{"enabled":true,"limitMiB":1,"keep":2,"dedupe":true,"autoClean":true}`

type backupFixture struct {
	app                     *app
	handler                 http.Handler
	key, other, ci, session string
}

func newBackupFixture(t *testing.T) *backupFixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := t.Context()
	for _, slug := range []string{"desk", "other"} {
		if _, err := db.CreateProject(ctx, store.Project{Slug: slug, Name: slug, Target: "linux-x64"}); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{db: db, master: randomBytes(32), origin: "https://dispatcher.example.test"}
	f := &backupFixture{a, a.routes(dir), newToken(), newToken(), newToken(), newToken()}
	for _, c := range []store.Credential{
		{ID: "a", Project: "desk", Name: "Desk", Kind: "client", Digest: digestToken(f.key)},
		{ID: "b", Project: "desk", Name: "Desk", Kind: "client", Digest: digestToken(f.other)},
		{ID: "ci", Project: "desk", Name: "CI", Kind: "upload", Digest: digestToken(f.ci)},
	} {
		if err := db.CreateCredential(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Unix()
	if err := db.CreateSession(ctx, store.Session{Digest: digestToken(f.session), Expires: now + 600}, now); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *backupFixture) request(method, path, key, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key == f.session {
		r.Header.Set("Origin", f.app.origin)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: f.session})
	} else if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	return r
}

func (f *backupFixture) serve(t *testing.T, r *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %.250s", r.Method, r.URL.Path, w.Code, want, w.Body.String())
	}
	return w
}

func (f *backupFixture) call(t *testing.T, method, path, key, body string, want int) string {
	t.Helper()
	return f.serve(t, f.request(method, path, key, body), want).Body.String()
}

func (f *backupFixture) settings(t *testing.T, body string) {
	t.Helper()
	f.call(t, "PUT", adminPath+"/backup-settings", f.session, body, 200)
}

func backupJSON[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDeviceBackupRoundTripAndIsolation(t *testing.T) {
	f := newBackupFixture(t)
	p := backupJSON[store.Project](t, f.call(t, "GET", adminPath, f.session, "", 200))
	if p.Backups != store.DefaultBackupSettings() {
		t.Fatalf("defaults: %+v", p.Backups)
	}
	f.call(t, "POST", devicePath, f.key, "no", 403)
	f.call(t, "GET", devicePath, f.key, "", 403)
	f.call(t, "GET", adminPath+"/backups", f.key, "", 401)
	r := f.request("PUT", adminPath+"/backup-settings", f.session, backupOn)
	r.Header.Del("Origin")
	f.serve(t, r, 403)
	f.settings(t, backupOn)
	for _, key := range []string{"", f.ci} {
		f.call(t, "POST", devicePath, key, "no", 401)
		f.call(t, "GET", devicePath, key, "", 401)
	}
	f.call(t, "GET", "/api/v1/projects/other/backups", f.key, "", 401)
	f.call(t, "GET", devicePath+"/latest", f.key, "", 404)
	f.call(t, "GET", devicePath+"/latest/download", f.key, "", 404)

	const payload = "\x00\xffsecret file\x01\n"
	r = f.request("POST", devicePath, f.key, payload)
	r.Header.Set("Content-Type", "application/zip")
	r.Header.Set("X-Backup-Filename", "%E6%97%A5%E5%8E%86.zip")
	r.Header.Set("X-Software-Version", "v2.5.1")
	r.Header.Set("X-Config-Version", "2")
	r.Header.Set("X-Backup-Note", "before%20update")
	r.Header.Set("X-SHA256", backupDigest([]byte(payload)))
	m := backupJSON[store.BackupMetadata](t, f.serve(t, r, 201).Body.String())
	if m.ID == "" || m.Size != int64(len(payload)) || m.Filename != "日历.zip" || m.ConfigVersion != "2" ||
		m.SoftwareVersion != "v2.5.1" || m.ContentType != "application/zip" || m.Note != "before update" ||
		m.SHA256 != backupDigest([]byte(payload)) || m.Created == 0 {
		t.Fatalf("metadata: %+v", m)
	}
	stored, err := f.app.db.DeviceBackup(t.Context(), "desk", "a", m.ID)
	if err != nil || bytes.Contains(stored.Sealed, []byte(payload)) {
		t.Fatalf("encrypted payload: %v", err)
	}
	stored.CredentialID = "b"
	if _, err := f.app.unseal(stored.Sealed, backupPurpose(stored)); err == nil {
		t.Fatal("ciphertext could be moved between keys")
	}
	if latest := backupJSON[store.BackupMetadata](t, f.call(t, "GET", devicePath+"/latest", f.key, "", 200)); latest != m {
		t.Fatalf("latest: %+v", latest)
	}
	for _, id := range []string{m.ID, "latest"} {
		w := f.serve(t, f.request("GET", devicePath+"/"+id+"/download", f.key, ""), 200)
		if w.Body.String() != payload || w.Header().Get("X-SHA256") != m.SHA256 || w.Header().Get("X-Backup-ID") != m.ID ||
			w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
			t.Fatal("download mismatch")
		}
	}
	if got := f.call(t, "GET", devicePath, f.other, "", 200); !strings.Contains(got, `"items":[]`) {
		t.Fatal(got)
	}
	f.call(t, "GET", devicePath+"/"+m.ID+"/download", f.other, "", 404)
	f.call(t, "GET", devicePath+"/"+m.ID+"/download", f.ci, "", 401)
	f.call(t, "DELETE", devicePath+"/"+m.ID, f.key, "", 404)
	f.call(t, "GET", adminPath+"/backups/b/"+m.ID+"/download", f.session, "", 404)
	f.call(t, "DELETE", adminPath+"/backups/b/"+m.ID, f.session, "", 404)
	f.call(t, "GET", "/api/admin/projects/other/backups/a", f.session, "", 404)
	if c, err := f.app.db.Credential(t.Context(), "desk", "client", "a"); err != nil || c.LastUsed != nil {
		t.Fatal("backups must not change the update check timestamp")
	}
	f.app.master = randomBytes(32)
	f.call(t, "GET", devicePath+"/latest/download", f.key, "", 500)
}

func TestBackupAdminHistoryAndLifecycle(t *testing.T) {
	f := newBackupFixture(t)
	f.settings(t, backupOn)
	const body = "sensitive config"
	first := backupJSON[store.BackupMetadata](t, f.call(t, "POST", devicePath, f.key, body, 201))
	path := adminPath + "/backups/a/" + first.ID
	list := backupJSON[struct {
		Items  []store.BackupDevice
		Totals store.BackupTotals
	}](t, f.call(t, "GET", adminPath+"/backups?status=with", f.session, "", 200))
	if len(list.Items) != 1 || list.Items[0].ID != "a" || list.Items[0].Count != 1 || list.Items[0].Latest == nil ||
		list.Totals != (store.BackupTotals{Devices: 2, WithBackups: 1, Count: 1, Size: int64(len(body))}) {
		t.Fatalf("list: %+v", list)
	}
	if got := f.call(t, "GET", adminPath+"/backups?status=empty", f.session, "", 200); !strings.Contains(got, `"id":"b"`) {
		t.Fatal(got)
	}
	if got := f.call(t, "GET", adminPath+"/credentials/client", f.session, "", 200); !strings.Contains(got, `"backupCount":1`) {
		t.Fatal(got)
	}
	f.call(t, "DELETE", adminPath, f.session, `{"confirmProject":"desk"}`, 409)
	f.call(t, "PUT", adminPath+"/archive", f.session, `{"archived":true,"confirmProject":"desk"}`, 204)
	f.call(t, "GET", devicePath, f.key, "", 409)
	f.call(t, "POST", devicePath, f.key, "new", 409)
	f.call(t, "GET", devicePath+"/latest/download", f.key, "", 409)
	f.call(t, "GET", path+"/download", f.session, "", 200)
	f.call(t, "PUT", adminPath+"/archive", f.session, `{"archived":false}`, 204)
	f.settings(t, strings.Replace(backupOn, "true", "false", 1))
	f.call(t, "GET", devicePath+"/latest/download", f.key, "", 403)
	f.call(t, "GET", adminPath+"/backups/a", f.session, "", 200)
	f.settings(t, backupOn)
	f.call(t, "DELETE", adminPath+"/credentials/client/a", f.session, "", 204)
	f.call(t, "POST", adminPath+"/credentials/client/a/hide", f.session, "", 204)
	f.call(t, "GET", devicePath+"/latest/download", f.key, "", 401)
	f.call(t, "POST", devicePath, f.key, "denied", 401)
	if got := f.call(t, "GET", adminPath+"/backups?status=revoked", f.session, "", 200); !strings.Contains(got, `"id":"a"`) {
		t.Fatal(got)
	}
	if got := f.call(t, "GET", path+"/download", f.session, "", 200); got != body {
		t.Fatal("wrong admin download")
	}
	f.call(t, "DELETE", path, f.session, "", 204)
	f.call(t, "GET", path+"/download", f.session, "", 404)
	if got := f.call(t, "GET", "/api/admin/activity?action=backup_deleted", f.session, "", 200); !strings.Contains(got, first.ID) || strings.Contains(got, body) {
		t.Fatal(got)
	}
	f.call(t, "DELETE", adminPath, f.session, `{"confirmProject":"desk"}`, 204)
}

func TestBackupRetention(t *testing.T) {
	f := newBackupFixture(t)
	f.settings(t, backupOn)
	put := func(value string, status int) string {
		t.Helper()
		return backupJSON[store.BackupMetadata](t, f.call(t, "POST", devicePath, f.key, value, status)).ID
	}
	a := put("one", 201)
	if put("one", 200) != a {
		t.Fatal("duplicate created new version")
	}
	f.call(t, "POST", devicePath, f.other, "one", 201)
	b := put("two", 201)
	c := put("one", 201)
	versions := backupJSON[page[store.BackupMetadata]](t, f.call(t, "GET", devicePath, f.key, "", 200))
	if len(versions.Items) != 2 || versions.Items[0].ID != c || versions.Items[1].ID != b {
		t.Fatalf("retention: %+v", versions)
	}
	f.call(t, "GET", devicePath+"/"+a+"/download", f.key, "", 404)
	f.call(t, "GET", devicePath+"/latest/download", f.other, "", 200)
	f.settings(t, `{"enabled":true,"limitMiB":1,"keep":1,"dedupe":false,"autoClean":false}`)
	f.call(t, "POST", devicePath, f.key, "one", 409)
	f.call(t, "GET", devicePath+"/"+b+"/download", f.key, "", 200)
	f.call(t, "DELETE", adminPath+"/backups/a/"+c, f.session, "", 204)
	if got := f.call(t, "GET", devicePath+"/latest/download", f.key, "", 200); got != "two" {
		t.Fatal(got)
	}
	f.settings(t, `{"enabled":true,"limitMiB":1,"keep":1,"dedupe":false,"autoClean":true}`)
	if put("two", 201) == b {
		t.Fatal("dedupe setting ignored")
	}
	f.call(t, "GET", devicePath+"/"+b+"/download", f.key, "", 404)
}

func TestBackupValidationAndConcurrentUploads(t *testing.T) {
	f := newBackupFixture(t)
	for _, v := range []string{"{}", strings.Replace(backupOn, ":1,", ":17,", 1), strings.Replace(backupOn, ":2,", ":0,", 1)} {
		f.call(t, "PUT", adminPath+"/backup-settings", f.session, v, 400)
	}
	f.settings(t, backupOn)
	f.call(t, "POST", devicePath, f.key, "", 400)
	large := strings.Repeat("a", 1<<20+1)
	f.call(t, "POST", devicePath, f.key, large, 413)
	r := f.request("POST", devicePath, f.key, large)
	r.ContentLength = -1
	f.serve(t, r, 413)
	for header, value := range map[string]string{"X-Backup-Filename": "..%2Ftest", "X-Backup-Note": "%0a", "X-Software-Version": strings.Repeat("a", 81), "X-SHA256": "bad"} {
		r := f.request("POST", devicePath, f.key, "data")
		r.Header.Set(header, value)
		f.serve(t, r, 400)
	}
	r = f.request("POST", devicePath, f.key, "data")
	r.Header.Set("Content-Type", "multipart/form-data")
	f.serve(t, r, 415)
	results := make(chan int, 2)
	for range 2 {
		go func() {
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, f.request("POST", devicePath, f.key, "same"))
			results <- w.Code
		}()
	}
	if x, y := <-results, <-results; !(x == 200 && y == 201 || x == 201 && y == 200) {
		t.Fatalf("expected one insert and one duplicate, got %d %d", x, y)
	}
	finish := f.startUpload(t, "in flight")
	f.call(t, "DELETE", adminPath+"/credentials/client/a", f.session, "", 204)
	if code := finish(); code != 401 {
		t.Fatalf("revocation during upload: %d", code)
	}
}

// Block the upload before EOF to change the device's access or limits mid-transfer.
func (f *backupFixture) startUpload(t *testing.T, body string) func() int {
	t.Helper()
	results := make(chan int, 1)
	reader, writer := io.Pipe()
	t.Cleanup(func() { writer.Close() })
	r := f.request("POST", devicePath, f.key, "")
	r.Body, r.ContentLength = reader, -1
	go func() {
		defer reader.Close()
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		results <- w.Code
	}()
	if _, err := writer.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	return func() int {
		writer.Close()
		return <-results
	}
}

func TestBackupLimitChangesBeforeCommit(t *testing.T) {
	f := newBackupFixture(t)
	f.settings(t, `{"enabled":true,"limitMiB":2,"keep":1,"dedupe":true,"autoClean":true}`)
	f.call(t, "POST", devicePath, f.key, "original", 201)
	finish := f.startUpload(t, strings.Repeat("x", (1<<20)+1))
	f.settings(t, `{"enabled":true,"limitMiB":1,"keep":1,"dedupe":true,"autoClean":true}`)
	if code := finish(); code != 413 {
		t.Fatalf("changed file limit during upload: %d", code)
	}
	if got := f.call(t, "GET", devicePath+"/latest/download", f.key, "", 200); got != "original" {
		t.Fatal("rejected upload replaced the original backup")
	}
	f.call(t, "POST", devicePath, f.key, strings.Repeat("x", 1<<20), 201)
}

func TestBackupDevicePagination(t *testing.T) {
	f := newBackupFixture(t)
	f.settings(t, backupOn)
	f.call(t, "POST", devicePath, f.key, "original", 201)
	for i := range 50 {
		id := "device-" + strconv.Itoa(i)
		err := f.app.db.CreateCredential(t.Context(), store.Credential{
			ID: id, Project: "desk", Name: id, Kind: "client", Digest: digestToken(newToken()),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	type result struct {
		page[store.BackupDevice]
		Totals store.BackupTotals
	}
	path := adminPath + "/backups?status=empty"
	first := backupJSON[result](t, f.call(t, "GET", path, f.session, "", 200))
	last := backupJSON[result](t, f.call(t, "GET", path+"&offset=50", f.session, "", 200))
	if first.Next == nil || *first.Next != 50 || len(first.Items) != 50 || last.Next != nil || len(last.Items) != 1 ||
		first.Totals.Devices != 52 || first.Totals.WithBackups != 1 || first.Totals != last.Totals {
		t.Fatal("incorrect pagination or project totals")
	}
	seen := make(map[string]bool)
	for _, item := range append(first.Items, last.Items...) {
		if item.ID == "a" || item.ID == "ci" || seen[item.ID] || item.Count != 0 {
			t.Fatalf("unexpected device %q", item.ID)
		}
		seen[item.ID] = true
	}
}
