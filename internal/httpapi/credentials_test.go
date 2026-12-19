package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const clientBatchPath = adminPath + "/credentials/client/batch"

func TestClientBatchKeys(t *testing.T) {
	f := newBackupFixture(t)
	const body = `{"names":[" 会议室-002 ","Desk, \"West\"","CI"],"note":"  一楼  "}`
	w := f.serve(t, f.request("POST", clientBatchPath, f.session, body), 201)
	created := backupJSON[page[issuedCredential]](t, w.Body.String()).Items
	if len(created) != 3 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), `"digest":`) {
		t.Fatal("expected three one-time credentials without digests")
	}
	list := f.call(t, "GET", adminPath+"/credentials/client", f.session, "", 200)
	log := f.call(t, "GET", "/api/admin/activity?project=desk&action=credential_created", f.session, "", 200)
	events := backupJSON[page[store.Activity]](t, log).Items
	if len(events) != len(created) || strings.Contains(list+log, `"key":`) {
		t.Fatal("expected one audit event per client and no keys in subsequent responses")
	}
	for i, want := range []string{"会议室-002", `Desk, "West"`, "CI"} {
		item := created[i]
		if item.Name != want || item.Note != "一楼" || item.ID == "" || item.Key == "" ||
			!strings.Contains(list, item.ID) || strings.Contains(list+log, item.Key) {
			t.Fatalf("invalid or leaked credential at index %d", i)
		}
		stored, err := f.app.db.ActiveCredential(t.Context(), "desk", "client", digestToken(item.Key))
		if err != nil || stored.ID != item.ID || stored.Name != want {
			t.Fatalf("key did not authenticate the expected client at index %d", i)
		}
		event := events[len(events)-1-i]
		if event.SubjectID != item.ID || event.Subject != want || event.Source != "web" {
			t.Fatalf("incorrect activity at index %d", i)
		}
	}

	f.settings(t, backupOn)
	f.call(t, "POST", devicePath, created[0].Key, "first device", 201)
	f.call(t, "GET", devicePath+"/latest", created[1].Key, "", 404)
	f.call(t, "GET", "/api/v1/projects/other/backups", created[0].Key, "", 401)
	f.call(t, "POST", clientBatchPath, f.session, body, 409)
	f.call(t, "DELETE", adminPath+"/credentials/client/"+created[0].ID, f.session, "", 204)
	f.call(t, "POST", clientBatchPath, f.session, `{"names":["会议室-002"]}`, 201)
	f.call(t, "GET", devicePath, created[0].Key, "", 401)
}

func TestClientBatchValidation(t *testing.T) {
	f := newBackupFixture(t)
	const body = `{"names":["A","B"]}`
	r := f.request("POST", clientBatchPath, f.key, body)
	r.Header.Set("Origin", f.app.origin)
	f.serve(t, r, 401)
	r = f.request("POST", clientBatchPath, f.session, body)
	r.Header.Del("Origin")
	f.serve(t, r, 403)
	f.call(t, "POST", adminPath+"/credentials/upload/batch", f.session, body, 404)
	f.call(t, "POST", "/api/admin/projects/missing/credentials/client/batch", f.session, body, 404)
	for _, invalid := range []string{
		`{"names":[]}`, `{"names":["A"," "]}`, `{"names":["A"," A "]}`, `{"names":["A","B\nC"]}`,
		`{"names":["A","B"],"ciPlatform":"CI"}`, `{"names":["A"],"replacesId":"ci"}`,
		`{"names":["A","` + strings.Repeat("名", 81) + `"]}`,
		`{"names":["A"],"note":"` + strings.Repeat("名", 241) + `"}`,
	} {
		f.call(t, "POST", clientBatchPath, f.session, invalid, 400)
	}
	f.call(t, "POST", clientBatchPath, f.session, `{"names":["A"," Desk "]}`, 409)
	list := f.call(t, "GET", adminPath+"/credentials/client", f.session, "", 200)
	log := f.call(t, "GET", "/api/admin/activity?project=desk&action=credential_created", f.session, "", 200)
	if len(backupJSON[page[store.Credential]](t, list).Items) != 2 || len(backupJSON[page[store.Activity]](t, log).Items) != 0 {
		t.Fatal("rejected batches must leave no clients or activities")
	}

	// A full batch can exceed both the default JSON limit and a credential list page.
	names := make([]string, 100)
	for i := range names {
		names[i] = fmt.Sprintf("%s%02d", strings.Repeat("名", 78), i)
	}
	oversized, err := json.Marshal(map[string]any{"names": append(names, "extra")})
	if err != nil {
		t.Fatal(err)
	}
	f.call(t, "POST", clientBatchPath, f.session, string(oversized), 400)
	data, err := json.Marshal(map[string]any{"names": names})
	if err != nil {
		t.Fatal(err)
	}
	result := f.call(t, "POST", clientBatchPath, f.session, string(data), 201)
	if len(backupJSON[page[issuedCredential]](t, result).Items) != len(names) {
		t.Fatal("creation response was truncated")
	}
}
