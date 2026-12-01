package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func TestReleasedArtifactIsSignedImmutableAndProjectScoped(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db, dir: filepath.Join(dir, "artifacts"), origin: "https://dispatcher.example.test", master: randomBytes(32), uploadSlots: make(chan struct{}, 1)}
	h := a.routes(dir)
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := a.seal(private.Seed(), "project-voyage")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, project := range []store.Project{
		{Slug: "voyage", Name: "Voyage", Target: "kindle-voyage", PublicKey: public, PrivateKey: sealed, Created: 1},
		{Slug: "other", Name: "Other", Target: "kindle-voyage", Created: 1},
	} {
		if _, err := db.CreateProject(ctx, project); err != nil {
			t.Fatal(err)
		}
	}
	client, uploadKey := newToken(), newToken()
	for _, credential := range []store.Credential{
		{ID: "client", Project: "voyage", Kind: "client", Name: "Voyage", Digest: digestToken(client), Created: 1},
		{ID: "ci", Project: "voyage", Kind: "upload", Name: "CI", Digest: digestToken(uploadKey), Created: 1},
	} {
		if err := db.CreateCredential(ctx, credential); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, route, token string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/projects/"+route, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/octet-stream")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, expected %d (%s)", method, route, w.Code, status, w.Body)
		}
		return w
	}

	first := kindleFixture("v1.0.1", public)
	post := "voyage/releases/v1.0.1"
	call("GET", "voyage/latest", client, nil, 204)
	call("POST", post, client, first, 401)
	call("GET", "voyage/latest", uploadKey, nil, 401)
	call("GET", "other/latest", client, nil, 401)
	call("POST", post, uploadKey, first, 201)
	call("POST", post, uploadKey, first, 200)
	replacement := bytes.Clone(first)
	replacement[len(replacement)-1] ^= 1
	call("POST", post, uploadKey, replacement, 409)
	call("POST", "voyage/releases/v1.0.0", uploadKey, kindleFixture("v1.0.0", public), 409)

	w := call("GET", "voyage/latest", client, nil, 200)
	var signed envelope
	if err := json.Unmarshal(w.Body.Bytes(), &signed); err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(public, signed.Manifest, signed.Signature) {
		t.Fatal("bad release signature")
	}
	var manifest signedManifest
	if err := json.Unmarshal(signed.Manifest, &manifest); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(first)
	if manifest.Project != "voyage" || manifest.Build != 1000001 || manifest.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("wrong identity in signed manifest")
	}
	download := call("GET", "voyage/releases/1000001/artifact", client, nil, 200)
	if !bytes.Equal(download.Body.Bytes(), first) {
		t.Fatal("downloaded bytes differ from signed artifact")
	}
	delivered, err := db.Release(ctx, "voyage", "v1.0.1")
	if err != nil || delivered.LastDownloadedAt == nil {
		t.Fatal("device download should update the release timestamp")
	}
	secondBuild := "voyage/releases/1000003/artifact"
	second := kindleFixture("v1.0.3", public)
	call("POST", "voyage/releases/v1.0.3", uploadKey, second, 201)
	call("GET", secondBuild, client, nil, 200)

	now := time.Now()
	session := newToken()
	if err := db.CreateSession(ctx, store.Session{Digest: digestToken(session), Expires: now.Add(time.Hour).Unix()}, now.Unix()); err != nil {
		t.Fatal(err)
	}
	admin := func(method, path, cookie, origin, contentType string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		if !strings.HasPrefix(path, "/activity") {
			path = "/projects" + path
		}
		r := httptest.NewRequest(method, "/api/admin"+path, bytes.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", contentType)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		}
		if method == http.MethodPut {
			r.Header.Set("If-Match", `""`)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
		return w
	}
	admin("POST", "/voyage/releases/v1.0.3/withdraw", "", a.origin, "", nil, 401)
	admin("POST", "/voyage/releases/v1.0.3/withdraw", session, "https://elsewhere.example.test", "", nil, 403)
	preview := admin("GET", "/voyage/releases/v1.0.3/withdraw", session, "", "", nil, 200)
	var afterWithdrawal struct{ Next *releaseReference }
	if err := json.Unmarshal(preview.Body.Bytes(), &afterWithdrawal); err != nil ||
		afterWithdrawal.Next == nil || afterWithdrawal.Next.Tag != "v1.0.1" {
		t.Fatal("wrong withdrawal preview")
	}
	admin("POST", "/voyage/releases/v1.0.3/withdraw", session, a.origin, "application/json", []byte(`{"expectedNextTag":""}`), 409)
	withdrawn := admin("POST", "/voyage/releases/v1.0.3/withdraw", session, a.origin, "application/json", []byte(`{"expectedNextTag":"v1.0.1","reason":"Package issue"}`), 200)
	var removed release
	if err := json.Unmarshal(withdrawn.Body.Bytes(), &removed); err != nil || removed.WithdrawalReason != "Package issue" {
		t.Fatal("expected the recorded withdrawal reason")
	}
	admin("POST", "/voyage/releases/v1.0.3/withdraw", session, a.origin, "", nil, 200)
	admin("GET", "/voyage/releases/v1.0.3/artifact", "", "", "", nil, 401)
	if result := admin("GET", "/voyage/releases/v1.0.3/artifact", session, "", "", nil, 200); !bytes.Equal(result.Body.Bytes(), second) {
		t.Fatal("admin artifact differs from the withdrawn release")
	}
	call("GET", secondBuild, client, nil, 404)
	call("HEAD", secondBuild, client, nil, 404)
	call("POST", "voyage/releases/v1.0.3", uploadKey, second, 409)
	call("POST", "voyage/releases/v1.0.2", uploadKey, kindleFixture("v1.0.2", public), 409)
	fallback := call("GET", "voyage/latest", client, nil, 200)
	if !bytes.Equal(w.Body.Bytes(), fallback.Body.Bytes()) {
		t.Fatal("expected the earlier signed release after withdrawal")
	}
	const draftTag = "v1.0.4"
	const draftPath = "releases/" + draftTag
	draftArtifact := kindleFixture(draftTag, public)
	admin("POST", "/voyage/releases", session, a.origin, "application/json", []byte(`{"tag":"v1.0.4"}`), 201)
	admin("PUT", "/voyage/"+draftPath+"/artifact", session, a.origin, "application/octet-stream", draftArtifact, 200)
	admin("GET", "/voyage/"+draftPath+"/artifact", session, "", "", nil, 200)

	details := admin("GET", "/voyage/"+draftPath, session, "", "", nil, 200)
	var draft struct {
		releaseRow
		Blockers []blocker
	}
	if err := json.Unmarshal(details.Body.Bytes(), &draft); err != nil || draft.Check != "verified" ||
		draft.UploadedAt == nil || len(draft.Blockers) != 0 || draft.DraftRevision == "" {
		t.Fatal("uploaded draft should be ready to publish")
	}
	if draft.LastDownloadedAt == nil {
		t.Fatal("admin download should be visible on the release detail")
	}
	edit, err := json.Marshal(map[string]string{"notes": "Update notes", "draftRevision": draft.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	admin("PUT", "/voyage/"+draftPath, session, a.origin, "application/json", edit, 204)
	admin("DELETE", "/voyage/"+draftPath, session, a.origin, "application/json", edit, 409)

	admin("PUT", "/voyage/artifact-verification", session, a.origin, "application/json", []byte(`{"name":"Renamed Voyage","verifyArtifacts":true}`), 200)
	overview := admin("GET", "?q=Renamed&target=kindle-voyage", session, "", "", nil, 200)
	var summary struct{ Items []projectOverview }
	if err := json.Unmarshal(overview.Body.Bytes(), &summary); err != nil || len(summary.Items) != 1 {
		t.Fatal("project search did not return the renamed project")
	}
	item := summary.Items[0]
	if item.Current == nil || item.Current.Tag != "v1.0.1" || item.LatestDraft == nil ||
		item.LatestDraft.Tag != draftTag || item.Drafts != 1 || item.Available != 1 || item.Withdrawn != 1 {
		t.Fatal("overview did not distinguish device-facing, draft and withdrawn releases")
	}

	filtered := admin("GET", "/voyage/releases?q=1000003&status=withdrawn&source=actions", session, "", "", nil, 200)
	var results struct{ Items []releaseRow }
	fingerprint := sha256.Sum256(public)
	if err := json.Unmarshal(filtered.Body.Bytes(), &results); err != nil || len(results.Items) != 1 ||
		results.Items[0].Tag != "v1.0.3" || results.Items[0].SigningFingerprint != hex.EncodeToString(fingerprint[:]) {
		t.Fatal("filtered list did not return the withdrawn signed build")
	}
	draftToDelete := admin("POST", "/voyage/releases", session, a.origin, "application/json", []byte(`{"tag":"v1.0.9"}`), 201)
	var obsolete release
	if err := json.Unmarshal(draftToDelete.Body.Bytes(), &obsolete); err != nil {
		t.Fatal(err)
	}
	remove, err := json.Marshal(map[string]string{"draftRevision": obsolete.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	admin("DELETE", "/voyage/releases/v1.0.9", session, a.origin, "application/json", remove, 204)
	admin("GET", "/voyage/releases/v1.0.9", session, "", "", nil, 404)
	admin("POST", "/voyage/releases", session, a.origin, "application/json", []byte(`{"tag":"v1.0.9"}`), 201)
	admin("DELETE", "/voyage/releases/v1.0.9", session, a.origin, "application/json", remove, 409)

	impactResponse := admin("GET", "/voyage/signing/impact", session, "", "", nil, 200)
	var impact struct {
		Count       int
		Version     string
		Fingerprint string
		Items       []releaseReference
	}
	if err := json.Unmarshal(impactResponse.Body.Bytes(), &impact); err != nil || impact.Count != 1 ||
		len(impact.Items) != 1 || impact.Items[0].Tag != "v1.0.1" || impact.Fingerprint != hex.EncodeToString(fingerprint[:]) {
		t.Fatal("unexpected affected versions")
	}
	revoke, err := json.Marshal(map[string]any{"publicKey": public, "confirmProject": "voyage", "impact": impact.Version})
	if err != nil {
		t.Fatal(err)
	}
	admin("DELETE", "/voyage/signing", "", a.origin, "application/json", revoke, 401)
	admin("DELETE", "/voyage/signing", session, "https://elsewhere.example.test", "application/json", revoke, 403)
	noConfirmation, err := json.Marshal(map[string]any{"publicKey": public, "impact": impact.Version})
	if err != nil {
		t.Fatal(err)
	}
	admin("DELETE", "/voyage/signing", session, a.origin, "application/json", noConfirmation, 400)
	staleImpact, err := json.Marshal(map[string]any{"publicKey": public, "confirmProject": "voyage", "impact": "0:-1"})
	if err != nil {
		t.Fatal(err)
	}
	admin("DELETE", "/voyage/signing", session, a.origin, "application/json", staleImpact, 409)
	revoked := admin("DELETE", "/voyage/signing", session, a.origin, "application/json", revoke, 200)
	var project projectResponse
	if err := json.Unmarshal(revoked.Body.Bytes(), &project); err != nil || project.Signing || project.SigningRevokedAt == nil {
		t.Fatal("expected revoked signing state")
	}
	admin("DELETE", "/voyage/signing", session, a.origin, "application/json", revoke, 200)
	admin("GET", "/voyage/signing", session, "", "", nil, 404)
	if sealed, err := db.PrivateKey(ctx, "voyage"); err != nil || len(sealed) != 0 {
		t.Fatal("revocation must clear the stored private key")
	}
	call("GET", "voyage/latest", client, nil, 204)
	call("GET", "voyage/releases/1000001/artifact", client, nil, 404)
	call("POST", "voyage/"+draftPath, uploadKey, draftArtifact, 409)

	regenerated := admin("POST", "/voyage/signing", session, a.origin, "", nil, 201)
	var newKey struct {
		Raw []byte
		store.SigningKey
	}
	if err := json.Unmarshal(regenerated.Body.Bytes(), &newKey); err != nil || newKey.Created == nil ||
		len(newKey.Raw) != ed25519.PublicKeySize || bytes.Equal(public, newKey.Raw) || newKey.Fingerprint == impact.Fingerprint {
		t.Fatal("expected a different public key")
	}
	admin("DELETE", "/voyage/signing", session, a.origin, "application/json", revoke, 409)
	admin("GET", "/voyage/signing", session, "", "", nil, 200)
	history := admin("GET", "/voyage/signing/history", session, "", "", nil, 200)
	var signingHistory struct{ Items []store.SigningKey }
	if err := json.Unmarshal(history.Body.Bytes(), &signingHistory); err != nil || len(signingHistory.Items) != 1 ||
		signingHistory.Items[0].Fingerprint != impact.Fingerprint || signingHistory.Items[0].Revoked == nil {
		t.Fatal("expected one historical revoked signing key")
	}
	draftDigest := sha256.Sum256(draftArtifact)
	admin("POST", "/voyage/"+draftPath+"/publish", session, a.origin, "application/json", []byte(`{"sha256":"`+hex.EncodeToString(draftDigest[:])+`"}`), 409)
	call("GET", "voyage/latest", client, nil, 204)
	call("POST", "voyage/releases/v1.0.5", uploadKey, kindleFixture("v1.0.5", newKey.Raw), 201)
	newest := call("GET", "voyage/latest", client, nil, 200)
	if err := json.Unmarshal(newest.Body.Bytes(), &signed); err != nil ||
		!ed25519.Verify(newKey.Raw, signed.Manifest, signed.Signature) || ed25519.Verify(public, signed.Manifest, signed.Signature) {
		t.Fatal("expected updates signed only by the replacement key")
	}
	call("GET", "voyage/releases/1000001/artifact", client, nil, 404)

	checked, err := db.Credential(ctx, "voyage", "client", "client")
	if err != nil || checked.LastUsed == nil {
		t.Fatal("a successful client check should update usage")
	}

	const uploadPath = "/voyage/credentials/upload"
	rotation := admin("POST", uploadPath, session, a.origin, "application/json", []byte(`{"name":"Replacement CI","note":"workflow","replacesId":"ci"}`), 201)
	var rotated struct {
		store.Credential
		Key string
	}
	if err := json.Unmarshal(rotation.Body.Bytes(), &rotated); err != nil || rotated.ReplacesID != "ci" || rotated.Note != "workflow" || rotated.Key == "" {
		t.Fatal("invalid replacement credential")
	}
	admin("POST", uploadPath, session, a.origin, "application/json", []byte(`{"name":"Duplicate","replacesId":"ci"}`), 409)
	pending := admin("GET", uploadPath+"?status=active", session, "", "", nil, 200)
	if !bytes.Contains(pending.Body.Bytes(), []byte(`"rotationPending":true`)) ||
		!bytes.Contains(pending.Body.Bytes(), []byte(`"replacementName":"Replacement CI"`)) {
		t.Fatal("expected the pending rotation to be visible on both credential rows")
	}
	finish := uploadPath + "/" + rotated.ID + "/complete-rotation"
	admin("POST", finish, session, a.origin, "", nil, 409)
	call("POST", "voyage/releases/v1.0.6", rotated.Key, []byte("invalid ELF"), 400)
	admin("POST", finish, session, a.origin, "", nil, 409)
	call("POST", "voyage/releases/v1.0.5", uploadKey, kindleFixture("v1.0.5", newKey.Raw), 200)
	call("POST", "voyage/releases/v1.0.6", rotated.Key, kindleFixture("v1.0.6", newKey.Raw), 201)
	admin("POST", finish, session, a.origin, "", nil, 204)
	admin("POST", finish, session, a.origin, "", nil, 204)
	call("POST", "voyage/releases/v1.0.5", uploadKey, first, 401)
	list := admin("GET", uploadPath+"?status=active", session, "", "", nil, 200)
	var keys struct{ Items []store.Credential }
	if err := json.Unmarshal(list.Body.Bytes(), &keys); err != nil || len(keys.Items) != 1 || keys.Items[0].ID != rotated.ID ||
		keys.Items[0].LastUsed == nil || bytes.Contains(list.Body.Bytes(), []byte(rotated.Key)) {
		t.Fatal("expected only the replacement credential, with usage and without the secret")
	}

	admin("GET", "/activity", "", "", "", nil, 401)
	logs := admin("GET", "/activity?project=voyage&action=artifact_rejected&from="+strconv.FormatInt(now.Add(-time.Minute).Unix(), 10), session, "", "", nil, 200)
	var events struct{ Items []store.Activity }
	if err := json.Unmarshal(logs.Body.Bytes(), &events); err != nil || len(events.Items) != 1 ||
		events.Items[0].ActorID != rotated.ID || events.Items[0].Source != "actions" || events.Items[0].Code != "invalid_elf" ||
		events.Items[0].Result != "rejected" || bytes.Contains(logs.Body.Bytes(), []byte(rotated.Key)) {
		t.Fatal("expected authenticated Actions rejection without the secret")
	}
	logs = admin("GET", "/activity?project=voyage&action=release_published", session, "", "", nil, 200)
	if err := json.Unmarshal(logs.Body.Bytes(), &events); err != nil || len(events.Items) != 4 ||
		events.Items[0].ActorID != rotated.ID || events.Items[0].Tag != "v1.0.6" {
		t.Fatal("expected one audit record per successful publication")
	}
	admin("DELETE", "/voyage/credentials/client/client", session, a.origin, "", nil, 204)
	call("GET", "voyage/latest", client, nil, 401)

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/admin/projects", nil))
	if w.Code != http.StatusForbidden {
		t.Fatal("admin mutation without same-origin header was allowed")
	}
}

func TestArtifactVerificationIsPerProjectAndAppliesToUnpublishedDrafts(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	session := newToken()
	now := time.Now()
	if err := db.CreateSession(ctx, store.Session{Digest: digestToken(session), Expires: now.Add(time.Hour).Unix()}, now.Unix()); err != nil {
		t.Fatal(err)
	}
	const origin = "https://dispatcher.example.test"
	h := New(db, filepath.Join(dir, "artifacts"), origin, randomBytes(32), netip.Prefix{}, dir)
	call := func(method, path, token string, body []byte, previousDigest *string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" || previousDigest != nil {
			r.Header.Set("Content-Type", "application/octet-stream")
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("X-Release-Build", "42")
		} else {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
			r.Header.Set("Origin", origin)
		}
		if previousDigest != nil {
			r.Header.Set("If-Match", strconv.Quote(*previousDigest))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
		return w
	}
	const projects = "/api/admin/projects"
	const kindle = projects + "/voyage"
	const android = projects + "/android"
	call("POST", projects, "", []byte(`{"slug":"voyage","name":"Voyage","target":"kindle-voyage","verifyArtifacts":true}`), nil, 201)
	call("POST", projects, "", []byte(`{"slug":"android","name":"Android","target":"android-arm64"}`), nil, 201)
	for _, path := range []string{kindle, android} {
		call("POST", path+"/signing", "", nil, nil, 201)
	}
	keys := make(map[string]string)
	for _, slug := range []string{"voyage", "android"} {
		token := newToken()
		if err := db.CreateCredential(ctx, store.Credential{ID: slug, Project: slug, Kind: "upload", Name: "CI", Digest: digestToken(token), Created: 1}); err != nil {
			t.Fatal(err)
		}
		keys[slug] = token
	}

	opaqueArtifact := []byte("unchecked artifact")
	const androidPublish = "/api/v1/projects/android/releases/v1.0.0"
	const kindlePublish = "/api/v1/projects/voyage/releases/v1.0.0"
	call("POST", androidPublish, keys["android"], opaqueArtifact, nil, 201)
	opaqueDigest := sha256.Sum256(opaqueArtifact)
	opaqueInput := []byte(`{"sha256":"` + hex.EncodeToString(opaqueDigest[:]) + `"}`)
	const androidVerify = android + "/releases/v1.0.0/artifact/verify"
	missingIdentity := call("POST", androidVerify, "", opaqueInput, nil, 400)
	if !strings.Contains(missingIdentity.Body.String(), "invalid_apk_identity") {
		t.Fatal("manual Android verification requires project package and certificate settings")
	}
	call("PUT", android+"/artifact-verification", "", []byte(`{"verifyArtifacts":true}`), nil, 400)
	call("PUT", android+"/artifact-verification", "", []byte(`{"verifyArtifacts":false,"apkPackage":"example.app","apkCertificate":"`+strings.Repeat("a", 64)+`"}`), nil, 200)
	invalidAPK := call("POST", androidVerify, "", opaqueInput, nil, 400)
	if !strings.Contains(invalidAPK.Body.String(), "invalid_apk") {
		t.Fatal("manual verification must check Android artifacts when automatic checks are off")
	}
	call("POST", kindlePublish, keys["voyage"], opaqueArtifact, nil, 400)
	call("PUT", android+"/artifact-verification", "", []byte(`{"verifyArtifacts":true}`), nil, 200)
	call("POST", androidPublish, keys["android"], opaqueArtifact, nil, 200)
	call("POST", "/api/v1/projects/android/releases/v1.0.2", keys["android"], opaqueArtifact, nil, 400)

	const tag = "v1.0.1"
	const draft = kindle + "/releases/" + tag
	call("POST", kindle+"/releases", "", []byte(`{"tag":"v1.0.1"}`), nil, 201)
	project, err := db.Project(ctx, "voyage")
	if err != nil {
		t.Fatal(err)
	}
	valid := kindleFixture(tag, project.PublicKey)
	emptyDigest := ""
	w := call("PUT", draft+"/artifact", "", valid, &emptyDigest, 200)
	var uploaded release
	if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	call("PUT", kindle+"/artifact-verification", "", []byte(`{"verifyArtifacts":false}`), nil, 200)
	w = call("PUT", draft+"/artifact", "", opaqueArtifact, &uploaded.Digest, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	call("PUT", kindle+"/artifact-verification", "", []byte(`{"verifyArtifacts":true}`), nil, 200)
	call("POST", draft+"/publish", "", []byte(`{"sha256":"`+uploaded.Digest+`"}`), nil, 409)
	call("PUT", kindle+"/artifact-verification", "", []byte(`{"verifyArtifacts":false}`), nil, 200)
	call("PUT", draft+"/artifact", "", valid, &uploaded.Digest, 200)
	digest := sha256.Sum256(valid)
	input := []byte(`{"sha256":"` + hex.EncodeToString(digest[:]) + `"}`)
	call("POST", draft+"/artifact/verify", "", opaqueInput, nil, 409)
	call("POST", draft+"/artifact/verify", "", input, nil, 204)
	call("PUT", kindle+"/artifact-verification", "", []byte(`{"verifyArtifacts":true}`), nil, 200)
	call("POST", draft+"/publish", "", input, nil, 200)

	call("PUT", kindle+"/artifact-verification", "", []byte(`{"verifyArtifacts":false}`), nil, 200)
	const uncheckedTag = "v1.0.2"
	const uncheckedPath = kindle + "/releases/" + uncheckedTag
	unchecked := kindleFixture(uncheckedTag, project.PublicKey)
	call("POST", "/api/v1/projects/voyage/releases/"+uncheckedTag, keys["voyage"], unchecked, nil, 201)
	uncheckedDigest := sha256.Sum256(unchecked)
	uncheckedInput := []byte(`{"sha256":"` + hex.EncodeToString(uncheckedDigest[:]) + `"}`)
	call("POST", uncheckedPath+"/artifact/verify", "", uncheckedInput, nil, 204)
	detail := call("GET", uncheckedPath, "", nil, nil, 200)
	var verified releaseRow
	if err := json.Unmarshal(detail.Body.Bytes(), &verified); err != nil ||
		verified.Check != "verified" || verified.Published == nil || verified.Withdrawn != nil {
		t.Fatal("manual verification should update the badge while the published release stays available")
	}
}

func kindleFixture(tag string, key ed25519.PublicKey) []byte {
	binaryBytes := make([]byte, 256)
	copy(binaryBytes, "\x7fELF\x01\x01\x01")
	binary.LittleEndian.PutUint16(binaryBytes[16:], 2)
	binary.LittleEndian.PutUint16(binaryBytes[18:], 40)
	binary.LittleEndian.PutUint32(binaryBytes[20:], 1)
	binary.LittleEndian.PutUint32(binaryBytes[24:], 0x1000)
	binary.LittleEndian.PutUint32(binaryBytes[28:], 52)
	binary.LittleEndian.PutUint16(binaryBytes[40:], 52)
	binary.LittleEndian.PutUint16(binaryBytes[42:], 32)
	binary.LittleEndian.PutUint16(binaryBytes[44:], 1)
	segment := binaryBytes[52:]
	binary.LittleEndian.PutUint32(segment, 1)
	binary.LittleEndian.PutUint32(segment[8:], 0x1000)
	binary.LittleEndian.PutUint32(segment[16:], uint32(len(binaryBytes)))
	binary.LittleEndian.PutUint32(segment[20:], uint32(len(binaryBytes)))
	binary.LittleEndian.PutUint32(segment[24:], 5)
	copy(binaryBytes[84:], append([]byte("OWLKVOYAGE-OTA-V1\x00"+tag+"\x00"), key...))
	return binaryBytes
}

func TestTOTPAcceptsAuthenticatorCodeOnce(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := time.Unix(59, 0)
	counter, ok := totpCounter(secret, "287082", -1, now)
	if !ok || counter != 1 {
		t.Fatal("expected the RFC 6238 SHA-1 test vector")
	}
	if _, ok := totpCounter(secret, "287082", counter, now); ok {
		t.Fatal("accepted a previously used code")
	}
}
