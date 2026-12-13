package httpapi

import (
	"net/http"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func (a *app) setBackupSettings(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled   *bool
		LimitMiB  int
		Keep      int
		Dedupe    *bool
		AutoClean *bool
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Enabled == nil || input.Dedupe == nil || input.AutoClean == nil ||
		input.LimitMiB < 1 || input.LimitMiB > 16 || input.Keep < 1 || input.Keep > 20 {
		problem(w, 400, "invalid_backup_settings", "请完整填写备份设置，单份上限为 1–16 MiB，每台设备保留 1–20 份。")
		return
	}
	settings := store.BackupSettings{
		Enabled: *input.Enabled, LimitMiB: input.LimitMiB, Keep: input.Keep,
		Dedupe: *input.Dedupe, AutoClean: *input.AutoClean,
	}
	ctx := r.Context()
	slug := r.PathValue("project")
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		p, err := tx.Project(ctx, slug)
		if err != nil || p.Backups == settings {
			return err
		}
		if err := tx.SetBackupSettings(ctx, slug, settings); err != nil {
			return err
		}
		return tx.AddActivity(ctx, webActivity(slug, "backup_settings_changed", slug))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, settings)
}

func (a *app) listBackupDevices(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	status := r.URL.Query().Get("status")
	if !oneOf(status, "", "with", "empty", "revoked") {
		problem(w, 400, "invalid_filters", "请检查设备备份筛选条件。")
		return
	}
	ctx := r.Context()
	offset := pageOffset(r)
	var totals store.BackupTotals
	var items []store.BackupDevice
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		var err error
		totals, err = tx.BackupTotals(ctx, p.Slug)
		if err != nil {
			return err
		}
		items, err = tx.BackupDevices(ctx, p.Slug, status, offset, 51)
		return err
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, struct {
		page[store.BackupDevice]
		Totals store.BackupTotals `json:"totals"`
	}{newPage(items, offset), totals})
}

func (a *app) adminBackupHistory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	device, err := a.db.Credential(ctx, r.PathValue("project"), "client", r.PathValue("credential"))
	if err != nil {
		report(w, err)
		return
	}
	items, err := a.db.BackupHistory(ctx, device.Project, device.ID)
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, struct {
		Device store.Credential       `json:"device"`
		Items  []store.BackupMetadata `json:"items"`
	}{device, items})
}

func (a *app) adminBackupDownload(w http.ResponseWriter, r *http.Request) {
	device, err := a.db.Credential(r.Context(), r.PathValue("project"), "client", r.PathValue("credential"))
	if err != nil {
		report(w, err)
		return
	}
	a.downloadBackup(w, r, device, true)
}

func (a *app) deleteBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		device, err := tx.Credential(ctx, r.PathValue("project"), "client", r.PathValue("credential"))
		if err != nil {
			return err
		}
		if err := tx.DeleteDeviceBackup(ctx, device.Project, device.ID, id); err != nil {
			return err
		}
		return tx.AddActivity(ctx, backupActivity(device, "backup_deleted", id, true))
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
