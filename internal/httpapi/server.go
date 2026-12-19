package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

type app struct {
	trustedProxy           netip.Prefix
	db                     *store.Store
	dir, origin            string
	master                 []byte
	limit, totpLimit       authLimiter
	shareLimit             authLimiter
	authSlots, uploadSlots chan struct{}
	backupSlots            chan struct{}
	github                 *githubActionsClient
	analysis               sync.Mutex
}

func New(db *store.Store, artifacts, origin string, key []byte, trustedProxy netip.Prefix, web string) http.Handler {
	a := &app{db: db, dir: artifacts, origin: origin, master: key, trustedProxy: trustedProxy,
		authSlots: make(chan struct{}, 2), uploadSlots: make(chan struct{}, 2), github: newGitHubActionsClient()}
	return a.routes(web)
}

func (a *app) localHTTP() bool {
	return strings.HasPrefix(a.origin, "http://localhost:") || a.origin == "http://localhost"
}

func (a *app) routes(web string) http.Handler {
	a.backupSlots = make(chan struct{}, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := a.db.Ping(r.Context()); err != nil {
			problem(w, 503, "unavailable", "服务暂不可用。")
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(web, "index.html"))
	})
	mux.Handle("GET /assets/", http.FileServerFS(os.DirFS(web)))

	mux.HandleFunc("GET /api/admin/setup", a.setupStatus)
	mux.HandleFunc("POST /api/admin/setup", a.setup)
	mux.HandleFunc("POST /api/admin/login", a.login)
	mux.HandleFunc("GET /api/admin/session", a.admin(func(w http.ResponseWriter, r *http.Request, _ []byte) {
		v, err := a.account(r.Context())
		if err != nil {
			internal(w, err)
			return
		}
		jsonResponse(w, 200, v)
	}))
	mux.HandleFunc("DELETE /api/admin/session", a.admin(func(w http.ResponseWriter, r *http.Request, session []byte) {
		if err := a.db.DeleteSession(r.Context(), session); err != nil {
			internal(w, err)
			return
		}
		a.setSession(w, "", -1)
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /api/admin/password", a.admin(a.changePassword))
	mux.HandleFunc("POST /api/admin/totp/setup", a.admin(a.totpSetup))
	mux.HandleFunc("POST /api/admin/totp/{change}", a.admin(func(w http.ResponseWriter, r *http.Request, session []byte) {
		switch r.PathValue("change") {
		case "enable":
			a.totpChange(w, r, session, true)
		case "disable":
			a.totpChange(w, r, session, false)
		default:
			notFound(w)
		}
	}))

	mux.HandleFunc("GET /api/admin/activity", a.adminHandler(a.listActivity))
	mux.HandleFunc("GET /api/admin/settings", a.adminHandler(a.getGlobalSettings))
	mux.HandleFunc("PUT /api/admin/settings", a.adminHandler(a.setGlobalSettings))
	mux.HandleFunc("GET /api/admin/projects", a.adminHandler(a.listProjects))
	mux.HandleFunc("POST /api/admin/projects", a.adminHandler(a.createProject))
	mux.HandleFunc("GET /api/admin/projects/{project}", a.adminHandler(a.projectOverview))
	mux.HandleFunc("DELETE /api/admin/projects/{project}", a.adminHandler(a.deleteProject))
	mux.HandleFunc("PUT /api/admin/projects/{project}/archive", a.adminHandler(a.setProjectArchive))
	mux.HandleFunc("PUT /api/admin/projects/{project}/backup-settings", a.adminHandler(a.setBackupSettings))
	mux.HandleFunc("GET /api/admin/projects/{project}/backups", a.adminHandler(a.listBackupDevices))
	mux.HandleFunc("GET /api/admin/projects/{project}/backups/{credential}", a.adminHandler(a.adminBackupHistory))
	mux.HandleFunc("GET /api/admin/projects/{project}/backups/{credential}/{id}/download", a.adminHandler(a.adminBackupDownload))
	mux.HandleFunc("DELETE /api/admin/projects/{project}/backups/{credential}/{id}", a.adminHandler(a.deleteBackup))
	mux.HandleFunc("GET /api/admin/projects/{project}/github", a.adminHandler(a.getGitHubBinding))
	mux.HandleFunc("PUT /api/admin/projects/{project}/github", a.adminHandler(a.setGitHubBinding))
	mux.HandleFunc("DELETE /api/admin/projects/{project}/github", a.adminHandler(a.deleteGitHubBinding))
	mux.HandleFunc("GET /api/admin/projects/{project}/github/runs", a.adminHandler(a.listGitHubRuns))
	mux.HandleFunc("PUT /api/admin/projects/{project}/artifact-verification", a.adminHandler(a.setProjectVerification))
	mux.HandleFunc("GET /api/admin/projects/{project}/artifact-script", a.adminHandler(a.getArtifactScript))
	mux.HandleFunc("PUT /api/admin/projects/{project}/artifact-script", a.adminHandler(a.setArtifactScript))
	mux.HandleFunc("POST /api/admin/projects/{project}/signing", a.adminHandler(a.createSigning))
	mux.HandleFunc("GET /api/admin/projects/{project}/signing", a.adminHandler(a.getSigning))
	mux.HandleFunc("DELETE /api/admin/projects/{project}/signing", a.adminHandler(a.revokeSigning))
	mux.HandleFunc("GET /api/admin/projects/{project}/signing/history", a.adminHandler(a.signingHistory))
	mux.HandleFunc("GET /api/admin/projects/{project}/signing/impact", a.adminHandler(a.signingImpact))
	mux.HandleFunc("GET /api/admin/projects/{project}/credentials/{kind}", a.adminHandler(a.listCredentials))
	mux.HandleFunc("POST /api/admin/projects/{project}/credentials/{kind}", a.adminHandler(a.createCredential))
	mux.HandleFunc("POST /api/admin/projects/{project}/credentials/client/batch", a.adminHandler(a.createClientBatch))
	mux.HandleFunc("DELETE /api/admin/projects/{project}/credentials/{kind}/{id}", a.adminHandler(a.revokeCredential))
	mux.HandleFunc("POST /api/admin/projects/{project}/credentials/{kind}/{id}/hide", a.adminHandler(a.hideCredential))
	mux.HandleFunc("PUT /api/admin/projects/{project}/credentials/{kind}/{id}", a.adminHandler(a.editCredential))
	mux.HandleFunc("POST /api/admin/projects/{project}/credentials/upload/{id}/complete-rotation", a.adminHandler(a.completeRotation))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases", a.adminHandler(a.listReleases))
	mux.HandleFunc("POST /api/admin/projects/{project}/releases", a.adminHandler(a.createRelease))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases/{tag}", a.adminHandler(a.releaseDetail))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases/{tag}/github", a.adminHandler(a.releaseGitHubRun))
	mux.HandleFunc("PUT /api/admin/projects/{project}/releases/{tag}", a.adminHandler(a.editDraft))
	mux.HandleFunc("DELETE /api/admin/projects/{project}/releases/{tag}", a.adminHandler(a.deleteDraft))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases/{tag}/artifact", a.adminHandler(a.adminDownload))
	mux.HandleFunc("PUT /api/admin/projects/{project}/releases/{tag}/artifact", a.adminHandler(a.uploadDraft))
	mux.HandleFunc("POST /api/admin/projects/{project}/releases/{tag}/artifact/verify", a.adminHandler(a.verifyStoredArtifact))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases/{tag}/artifact/analysis", a.adminHandler(a.analyzeArtifact))
	mux.HandleFunc("POST /api/admin/projects/{project}/releases/{tag}/publish", a.adminHandler(a.publishDraft))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases/{tag}/withdraw", a.adminHandler(a.withdrawalPreview))
	mux.HandleFunc("POST /api/admin/projects/{project}/releases/{tag}/withdraw", a.adminHandler(a.withdrawRelease))
	mux.HandleFunc("GET /api/admin/projects/{project}/releases/{tag}/shares", a.adminHandler(a.listReleaseShares))
	mux.HandleFunc("POST /api/admin/projects/{project}/releases/{tag}/shares", a.adminHandler(a.createReleaseShare))
	mux.HandleFunc("DELETE /api/admin/projects/{project}/releases/{tag}/shares/{id}", a.adminHandler(a.revokeReleaseShare))

	mux.HandleFunc("GET /share.css", shareStylesheet)
	mux.HandleFunc("GET /share/{token}", a.sharePage)
	mux.HandleFunc("GET /share/{token}/download", a.shareDownload)
	mux.HandleFunc("POST /share/{token}/download", a.shareDownload)

	mux.HandleFunc("POST /api/v1/projects/{project}/releases/{tag}", a.publishCI)
	mux.HandleFunc("GET /api/v1/projects/{project}/latest", a.latest)
	mux.HandleFunc("GET /api/v1/projects/{project}/ota", a.esp32OTA)
	mux.HandleFunc("POST /api/v1/projects/{project}/backups", a.uploadBackup)
	mux.HandleFunc("GET /api/v1/projects/{project}/backups", a.deviceBackupHistory(false))
	mux.HandleFunc("GET /api/v1/projects/{project}/backups/latest", a.deviceBackupHistory(true))
	mux.HandleFunc("GET /api/v1/projects/{project}/backups/{id}/download", a.deviceBackupDownload)
	mux.HandleFunc("GET /api/v1/projects/{project}/releases/{build}/artifact", a.download)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if a.localHTTP() {
			if !strings.EqualFold(r.Host, strings.TrimPrefix(a.origin, "http://")) {
				problem(w, 403, "host_denied", "请使用配置的 localhost 地址访问后台。")
				return
			}
		} else {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if !strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if strings.HasPrefix(r.URL.Path, "/api/admin/") && r.Method != http.MethodGet && r.Method != http.MethodHead &&
			(len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != a.origin) {
			problem(w, 403, "origin_denied", "请求来源不匹配，请检查升级服务地址。")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *app) admin(next func(http.ResponseWriter, *http.Request, []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if session, ok := a.requireSession(w, r); ok {
			next(w, r, session)
		}
	}
}

func (a *app) adminHandler(next http.HandlerFunc) http.HandlerFunc {
	return a.admin(func(w http.ResponseWriter, r *http.Request, _ []byte) { next(w, r) })
}

func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, status int, code, message string) {
	jsonResponse(w, status, map[string]string{"error": code, "message": message})
}

func notFound(w http.ResponseWriter) { problem(w, 404, "not_found", "找不到该记录。") }

func internal(w http.ResponseWriter, err error) {
	log.Printf("Release Dispatcher error: %v", err)
	problem(w, 500, "internal_error", "操作失败，请稍后重试。")
}

type apiError struct {
	status        int
	code, message string
}

func (e *apiError) Error() string { return e.code }

func report(w http.ResponseWriter, err error) {
	var typed *apiError
	switch {
	case errors.As(err, &typed):
		problem(w, typed.status, typed.code, typed.message)
	case errors.Is(err, store.ErrNotFound):
		notFound(w)
	default:
		internal(w, err)
	}
}

func issue(status int, code, message string) error {
	return &apiError{status, code, message}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	return decodeJSONLimit(w, r, value, 8192)
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		problem(w, 415, "bad_content_type", "请求必须使用 JSON。")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil || decoder.Decode(new(any)) != io.EOF {
		problem(w, 400, "invalid_json", "请求格式不正确。")
		return false
	}
	return true
}
