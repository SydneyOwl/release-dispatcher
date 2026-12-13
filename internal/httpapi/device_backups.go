package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func checkBackupAccess(p project) error {
	if p.ArchivedAt != nil {
		return archivedProject()
	}
	if !p.Backups.Enabled {
		return issue(403, "backups_disabled", "此项目未启用设备备份。")
	}
	return nil
}

func (a *app) authorizeBackup(w http.ResponseWriter, r *http.Request) (project, store.Credential, []byte, bool) {
	p, device, digest, ok := a.authorizeProject(w, r, "client")
	if ok {
		if err := checkBackupAccess(p); err != nil {
			report(w, err)
			ok = false
		}
	}
	return p, device, digest, ok
}

// Limit the memory used by whole-file encryption and decryption independently of release uploads.
func (a *app) backupSlot(w http.ResponseWriter) bool {
	select {
	case a.backupSlots <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "5")
		problem(w, 429, "backup_busy", "正在处理其他备份，请稍后重试。")
		return false
	}
}

func backupPurpose(b store.DeviceBackup) string {
	return "device-backup/v1/" + b.Project + "/" + b.CredentialID + "/" + b.ID
}

func backupDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func backupActivity(device store.Credential, action, id string, admin bool) store.Activity {
	event := webActivity(device.Project, action, device.Name)
	event.SubjectID = id
	if !admin {
		event.Source, event.Actor, event.ActorID = "device", device.Name, device.ID
	}
	return event
}

func backupMetadata(r *http.Request) (store.BackupMetadata, error) {
	var m store.BackupMetadata
	m.ContentType = r.Header.Get("Content-Type")
	if m.ContentType == "" {
		m.ContentType = "application/octet-stream"
	}
	kind, _, err := mime.ParseMediaType(m.ContentType)
	if err != nil || !strings.Contains(kind, "/") || strings.HasPrefix(kind, "multipart/") ||
		len(m.ContentType) > 255 || !utf8.ValidString(m.ContentType) || strings.ContainsFunc(m.ContentType, unicode.IsControl) ||
		len(r.Header.Values("Content-Type")) > 1 || len(r.Header.Values("Content-Encoding")) > 0 {
		return m, issue(415, "invalid_backup_type", "请直接上传原始备份文件。")
	}
	for _, field := range []struct {
		key  string
		dest *string
		max  int
	}{
		{"X-Backup-Filename", &m.Filename, 255},
		{"X-Backup-Note", &m.Note, 240},
		{"X-Software-Version", &m.SoftwareVersion, 80},
		{"X-Config-Version", &m.ConfigVersion, 80},
	} {
		value, err := url.PathUnescape(r.Header.Get(field.key))
		if err != nil || len(r.Header.Values(field.key)) > 1 || !utf8.ValidString(value) ||
			strings.ContainsFunc(value, unicode.IsControl) || utf8.RuneCountInString(value) > field.max {
			return m, issue(400, "invalid_backup_metadata", "请检查备份文件名、版本和备注。")
		}
		*field.dest = strings.TrimSpace(value)
	}
	if len(m.Filename) > 255 || m.Filename == "." || m.Filename == ".." || strings.ContainsAny(m.Filename, "/\\:") {
		return m, issue(400, "invalid_backup_filename", "备份文件名不能包含路径。")
	}
	m.ID = base64.RawURLEncoding.EncodeToString(randomBytes(18))
	if m.Filename == "" {
		m.Filename = "backup-" + m.ID + ".bin"
	}
	return m, nil
}

func tooLargeBackup() error {
	return issue(413, "backup_too_large", "备份超过项目的单份大小上限。")
}

func readBackup(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if r.ContentLength > limit {
		return nil, tooLargeBackup()
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var overflow *http.MaxBytesError
	switch {
	case errors.As(err, &overflow):
		return nil, tooLargeBackup()
	case err != nil || (r.ContentLength >= 0 && r.ContentLength != int64(len(body))):
		return nil, issue(400, "incomplete_upload", "上传中断，请重试。")
	case len(body) == 0:
		return nil, issue(400, "empty_backup", "备份不能为空。")
	}
	return body, nil
}

func (a *app) uploadBackup(w http.ResponseWriter, r *http.Request) {
	p, device, digest, ok := a.authorizeBackup(w, r)
	if !ok || !a.backupSlot(w) {
		return
	}
	defer func() { <-a.backupSlots }()
	m, err := backupMetadata(r)
	if err != nil {
		report(w, err)
		return
	}
	data, err := readBackup(w, r, int64(p.Backups.LimitMiB)<<20)
	if err != nil {
		report(w, err)
		return
	}
	m.Size, m.SHA256 = int64(len(data)), backupDigest(data)
	if expected := r.Header.Values("X-SHA256"); len(expected) > 1 || (len(expected) == 1 && !strings.EqualFold(expected[0], m.SHA256)) {
		problem(w, 400, "backup_digest_mismatch", "备份 SHA-256 与上传内容不匹配。")
		return
	}
	b := store.DeviceBackup{Project: p.Slug, CredentialID: device.ID, BackupMetadata: m}
	b.Sealed, err = a.seal(data, backupPurpose(b))
	if err != nil {
		internal(w, err)
		return
	}
	ctx := r.Context()
	duplicate := false
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		// The key and project limits may have changed while reading the request.
		current, err := tx.ActiveCredential(ctx, p.Slug, "client", digest)
		if errors.Is(err, store.ErrNotFound) || (err == nil && current.ID != device.ID) {
			return errInvalidKey
		}
		if err != nil {
			return err
		}
		latest, err := tx.Project(ctx, p.Slug)
		if err != nil {
			return err
		}
		if err := checkBackupAccess(latest); err != nil {
			return err
		}
		cfg := latest.Backups
		if b.Size > int64(cfg.LimitMiB)<<20 {
			return tooLargeBackup()
		}
		history, err := tx.BackupHistory(ctx, p.Slug, device.ID)
		if err != nil {
			return err
		}
		if cfg.Dedupe && len(history) > 0 && history[0].SHA256 == b.SHA256 {
			duplicate = true
			b.BackupMetadata = history[0]
			return tx.AddActivity(ctx, backupActivity(device, "backup_duplicate", b.ID, false))
		}
		if !cfg.AutoClean && len(history) >= cfg.Keep {
			return issue(409, "backup_limit_reached", "已达到保留上限，请联系管理员清理历史备份。")
		}
		b.Created = time.Now().Unix()
		if err := tx.CreateDeviceBackup(ctx, b); err != nil {
			return err
		}
		if err := tx.AddActivity(ctx, backupActivity(device, "backup_uploaded", b.ID, false)); err != nil {
			return err
		}
		for i := cfg.Keep - 1; i < len(history); i++ {
			id := history[i].ID
			if err := tx.DeleteDeviceBackup(ctx, p.Slug, device.ID, id); err != nil {
				return err
			}
			if err := tx.AddActivity(ctx, backupActivity(device, "backup_pruned", id, false)); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errInvalidKey) {
		invalidKey(w)
		return
	}
	if err != nil {
		report(w, err)
		return
	}
	status := http.StatusCreated
	if duplicate {
		status = http.StatusOK
	}
	jsonResponse(w, status, struct {
		store.BackupMetadata
		Duplicate bool `json:"duplicate"`
	}{b.BackupMetadata, duplicate})
}

func (a *app) deviceBackupHistory(latest bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, device, _, ok := a.authorizeBackup(w, r)
		if !ok {
			return
		}
		items, err := a.db.BackupHistory(r.Context(), p.Slug, device.ID)
		if err != nil {
			report(w, err)
			return
		}
		if latest {
			if len(items) == 0 {
				notFound(w)
				return
			}
			jsonResponse(w, 200, items[0])
			return
		}
		writePage(w, items, 0)
	}
}

func (a *app) deviceBackupDownload(w http.ResponseWriter, r *http.Request) {
	_, device, _, ok := a.authorizeBackup(w, r)
	if ok {
		a.downloadBackup(w, r, device, false)
	}
}

func (a *app) downloadBackup(w http.ResponseWriter, r *http.Request, device store.Credential, admin bool) {
	if !a.backupSlot(w) {
		return
	}
	defer func() { <-a.backupSlots }()
	ctx := r.Context()
	b, err := a.db.DeviceBackup(ctx, device.Project, device.ID, r.PathValue("id"))
	if err != nil {
		report(w, err)
		return
	}
	data, err := a.unseal(b.Sealed, backupPurpose(b))
	if err != nil || int64(len(data)) != b.Size || backupDigest(data) != b.SHA256 {
		problem(w, 500, "backup_corrupt", "备份解密或完整性校验失败。")
		return
	}
	if r.Method == http.MethodGet {
		if err := a.db.AddActivity(ctx, backupActivity(device, "backup_downloaded", b.ID, admin)); err != nil {
			internal(w, err)
			return
		}
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": b.Filename}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-SHA256", b.SHA256)
	w.Header().Set("X-Backup-ID", b.ID)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}
