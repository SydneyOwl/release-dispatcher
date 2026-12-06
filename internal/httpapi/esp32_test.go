package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func esp32Fixture(chipID uint16, withHash bool) []byte {
	image := make([]byte, 24)
	image[0], image[1] = 0xe9, 2
	binary.LittleEndian.PutUint16(image[12:14], chipID)
	if withHash {
		image[23] = 1
	}
	descriptor := make([]byte, 256)
	binary.LittleEndian.PutUint32(descriptor, 0xabcd5432)
	copy(descriptor[16:], "1.0.0")
	checksum := byte(0xef)
	for _, data := range [][]byte{descriptor, []byte("application code")} {
		entry := make([]byte, 8)
		binary.LittleEndian.PutUint32(entry[4:], uint32(len(data)))
		image = append(image, entry...)
		image = append(image, data...)
		for _, value := range data {
			checksum ^= value
		}
	}
	for len(image)%16 != 15 {
		image = append(image, 0)
	}
	image = append(image, checksum)
	if withHash {
		digest := sha256.Sum256(image)
		image = append(image, digest[:]...)
	}
	return image
}

func TestESP32ApplicationValidation(t *testing.T) {
	chips := map[string]uint16{
		"esp32": 0, "esp32-s2": 2, "esp32-s3": 9, "esp32-c2": 12, "esp32-c3": 5,
		"esp32-c5": 23, "esp32-c6": 13, "esp32-c61": 20, "esp32-h2": 16, "esp32-p4": 18,
	}
	path := filepath.Join(t.TempDir(), "firmware.bin")
	check := func(image []byte, chip uint16, code string) {
		t.Helper()
		if err := os.WriteFile(path, image, 0600); err != nil {
			t.Fatal(err)
		}
		err := validateESP32(path, chip)
		if code == "" {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		var api *apiError
		if !errors.As(err, &api) || api.code != code {
			t.Fatalf("got %v, want %s", err, code)
		}
	}
	for target, chip := range chips {
		t.Run(target, func(t *testing.T) {
			metadata, ok := store.LookupReleaseTarget(target)
			if !ok || metadata.Platform != "esp32" || metadata.ESPChipID != chip {
				t.Fatalf("incorrect target metadata: %+v", metadata)
			}
			check(esp32Fixture(chip, true), chip, "")
			check(esp32Fixture(chip, false), chip, "")
		})
	}
	valid := esp32Fixture(5, true)
	check(valid, 0, "wrong_esp32_chip")
	for _, size := range []int{0, 1, 23, 24, 31, 32, 100, 287, len(valid) - 33, len(valid) - 1} {
		t.Run("truncated-"+strconv.Itoa(size), func(t *testing.T) {
			check(valid[:size], 5, "invalid_esp32_image")
		})
	}
	for name, mutate := range map[string]func([]byte){
		"magic":        func(b []byte) { b[0] = 0 },
		"no-segments":  func(b []byte) { b[1] = 0 },
		"too-many":     func(b []byte) { b[1] = 17 },
		"hash-flag":    func(b []byte) { b[23] = 2 },
		"bootloader":   func(b []byte) { b[32] = 0 },
		"short-desc":   func(b []byte) { binary.LittleEndian.PutUint32(b[28:32], 4) },
		"segment-size": func(b []byte) { binary.LittleEndian.PutUint32(b[28:32], 0xffffffff) },
		"checksum":     func(b []byte) { b[len(b)-33] ^= 1 },
		"hash":         func(b []byte) { b[len(b)-1] ^= 1 },
	} {
		t.Run(name, func(t *testing.T) {
			image := bytes.Clone(valid)
			mutate(image)
			check(image, 5, "invalid_esp32_image")
		})
	}
	check(append(make([]byte, 0x1000), valid...), 5, "invalid_esp32_image")
}

func TestESP32OTAReleaseLifecycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db, dir: filepath.Join(dir, "artifacts"), origin: "https://dispatcher.example.test", master: randomBytes(32), uploadSlots: make(chan struct{}, 1)}
	handler := a.routes(dir)
	session, err := createSession(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	admin := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/admin/projects"+path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", a.origin)
		r.AddCookie(&http.Cookie{Name: a.sessionCookieName(), Value: session})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
		return w
	}
	admin("POST", "", `{"slug":"device","name":"Device","target":"esp32-c3","verifyArtifacts":true}`, 201)
	admin("POST", "", `{"slug":"other","name":"Other","target":"esp32"}`, 201)
	admin("POST", "", `{"slug":"desktop","name":"Desktop","target":"linux-x64"}`, 201)
	admin("POST", "/device/signing", `{}`, 201)
	client, upload, other, desktop := newToken(), newToken(), newToken(), newToken()
	for _, credential := range []store.Credential{
		{ID: "client", Project: "device", Kind: "client", Name: "Device", Digest: digestToken(client), Created: 1},
		{ID: "upload", Project: "device", Kind: "upload", Name: "CI", Digest: digestToken(upload), Created: 1},
		{ID: "other", Project: "other", Kind: "client", Name: "Other", Digest: digestToken(other), Created: 1},
		{ID: "desktop", Project: "desktop", Kind: "client", Name: "Desktop", Digest: digestToken(desktop), Created: 1},
	} {
		if err := db.CreateCredential(ctx, credential); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, route, token string, body []byte, headers map[string]string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/projects/"+route, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set("X-Artifact-Filename", "firmware.bin")
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, route, w.Code, status, w.Body)
		}
		return w
	}
	ota := "device/ota?current_build="
	call("GET", ota+"0", "", nil, nil, 401)
	call("GET", ota+"0", upload, nil, nil, 401)
	call("GET", ota+"0", other, nil, nil, 401)
	call("GET", "desktop/ota?current_build=0", desktop, nil, nil, 404)
	for _, build := range []string{"", "-1", "no", "v1.0.0", "1000000000", "01", "0&current_build=1"} {
		call("GET", ota+build, client, nil, nil, 400)
	}
	call("HEAD", ota+"0", client, nil, nil, 304)
	credential, err := db.Credential(ctx, "device", "client", "client")
	if err != nil || credential.LastUsed != nil {
		t.Fatalf("HEAD must not record a device check: %+v, %v", credential, err)
	}
	call("GET", ota+"0", client, nil, nil, 304)
	credential, err = db.Credential(ctx, "device", "client", "client")
	if err != nil || credential.LastUsed == nil {
		t.Fatalf("an empty successful check must record usage: %+v, %v", credential, err)
	}
	first := esp32Fixture(5, true)
	call("POST", "device/releases/v1.0.0", upload, esp32Fixture(9, true), nil, 400)
	call("POST", "device/releases/v1.0.0", upload, []byte("not firmware"), nil, 400)
	call("POST", "device/releases/v1.0.0", upload, first, nil, 201)
	call("POST", "device/releases/v1.0.0", upload, first, nil, 200)
	head := call("HEAD", ota+"0", client, nil, nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(first)) {
		t.Fatal("HEAD must return the image length and no body")
	}
	v, err := db.Release(ctx, "device", "v1.0.0")
	if err != nil || v.LastDownloadedAt != nil {
		t.Fatalf("HEAD must not record a download: %+v, %v", v, err)
	}
	w := call("GET", ota+"0", client, nil, nil, 200)
	sha, checksum := sha256.Sum256(first), md5.Sum(first)
	if !bytes.Equal(w.Body.Bytes(), first) || w.Header().Get("Content-Type") != "application/octet-stream" ||
		w.Header().Get("Content-Length") != strconv.Itoa(len(first)) ||
		w.Header().Get("X-SHA256") != hex.EncodeToString(sha[:]) || w.Header().Get("X-MD5") != hex.EncodeToString(checksum[:]) ||
		w.Header().Get("X-Release-Build") != "1000000" || w.Header().Get("X-Release-Tag") != "v1.0.0" {
		t.Fatalf("incorrect OTA payload or headers: %v", w.Header())
	}
	v, err = db.Release(ctx, "device", "v1.0.0")
	if err != nil || v.LastDownloadedAt == nil {
		t.Fatal("OTA must record a completed artifact download")
	}
	for _, build := range []string{"1000000", "1000001", "999999999"} {
		w := call("GET", ota+build, client, nil, nil, 304)
		if w.Body.Len() != 0 {
			t.Fatal("no update must have no response body")
		}
	}
	partial := call("GET", ota+"0", client, nil, map[string]string{"Range": "bytes=0-31"}, 206)
	if !bytes.Equal(partial.Body.Bytes(), first[:32]) {
		t.Fatal("OTA range response differs from the firmware")
	}
	var envelope envelope
	latest := call("GET", "device/latest", client, nil, nil, 200)
	if err := json.Unmarshal(latest.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	p, err := db.Project(ctx, "device")
	if err != nil || !ed25519.Verify(p.PublicKey, envelope.Manifest, envelope.Signature) {
		t.Fatal("ESP32 releases must retain signed manifest support")
	}
	call("POST", "device/releases/v1.0.1", upload, first, nil, 201)
	call("GET", ota+"1000000", client, nil, nil, 200)
	admin("POST", "/device/releases/v1.0.1/withdraw", `{}`, 200)
	call("GET", ota+"1000000", client, nil, nil, 304)
	older := call("GET", ota+"0", client, nil, nil, 200)
	if older.Header().Get("X-Release-Tag") != "v1.0.0" {
		t.Fatal("OTA must skip withdrawn releases")
	}
	admin("PUT", "/device/archive", `{"archived":true,"confirmProject":"device"}`, 204)
	call("GET", ota+"0", client, nil, nil, 304)
	admin("PUT", "/device/archive", `{"archived":false}`, 204)
	call("GET", ota+"0", client, nil, nil, 200)
	admin("POST", "/device/releases/v1.0.0/withdraw", `{}`, 200)
	call("GET", ota+"0", client, nil, nil, 304)
	if err := db.RevokeCredential(ctx, "device", "client", "client", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	call("GET", ota+"0", client, nil, nil, 401)
}
