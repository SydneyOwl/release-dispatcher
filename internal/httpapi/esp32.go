package httpapi

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

// esp32OTA serves an application image directly to Arduino HTTPUpdate or
// ESP-IDF esp_https_ota. Both clients treat 304 as no available update.
func (a *app) esp32OTA(w http.ResponseWriter, r *http.Request) {
	p, credential, _, ok := a.authorizeProject(w, r, "client")
	if !ok {
		return
	}
	target, _ := store.LookupReleaseTarget(p.Target)
	if target.Platform != "esp32" {
		notFound(w)
		return
	}
	values := r.URL.Query()["current_build"]
	if len(values) != 1 {
		problem(w, 400, "invalid_current_build", "请提供设备当前的构建号 current_build（0–999999999）。")
		return
	}
	current, err := strconv.Atoi(values[0])
	if err != nil || current < 0 || current > 999999999 || strconv.Itoa(current) != values[0] {
		problem(w, 400, "invalid_current_build", "请提供设备当前的构建号 current_build（0–999999999）。")
		return
	}
	ctx := r.Context()
	var v release
	if p.ArchivedAt == nil {
		v, err = a.db.LatestAvailableArtifact(ctx, p.Slug)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			internal(w, err)
			return
		}
	}
	if r.Method == http.MethodGet {
		if err := a.db.MarkCredentialUsed(ctx, credential, time.Now().Unix(), 60); err != nil {
			log.Printf("Release Dispatcher: could not record ESP32 update check: %v", err)
		}
	}
	if p.ArchivedAt != nil || errors.Is(err, store.ErrNotFound) || v.Build <= current {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("X-Release-Tag", v.Tag)
	w.Header().Set("X-Release-Build", strconv.Itoa(v.Build))
	w.Header().Set("X-SHA256", v.Digest)
	if v.MD5 != "" {
		w.Header().Set("X-MD5", v.MD5)
	}
	a.serveArtifact(w, r, p, v)
}
