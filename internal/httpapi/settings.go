package httpapi

import (
	"net/http"

	"github.com/SydneyOwl/release-dispatcher/internal/settings"
	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func settingsResponse(w http.ResponseWriter, config store.GlobalSettings) {
	jsonResponse(w, http.StatusOK, struct {
		store.GlobalSettings
		Defaults        settings.Limits           `json:"defaults"`
		Bounds          map[string]settings.Range `json:"bounds"`
		LegacyUploadMiB map[string]int            `json:"fixedUploadMiB"`
	}{
		GlobalSettings:  config,
		Defaults:        settings.DefaultLimits(),
		Bounds:          settings.LimitBounds(),
		LegacyUploadMiB: map[string]int{"kindle": config.Values.ArtifactUploadMiB, "android": config.Values.ArtifactUploadMiB},
	})
}

func (a *app) getGlobalSettings(w http.ResponseWriter, r *http.Request) {
	config, err := a.db.GlobalSettings(r.Context())
	if err != nil {
		internal(w, err)
		return
	}
	settingsResponse(w, config)
}

func (a *app) setGlobalSettings(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Revision *int            `json:"revision"`
		Values   settings.Limits `json:"values"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Revision == nil || *input.Revision < 0 {
		problem(w, 400, "invalid_settings_revision", "请刷新后再保存全局设置。")
		return
	}
	if err := input.Values.Validate(); err != nil {
		problem(w, 400, "invalid_global_settings", err.Error()+"。")
		return
	}
	ctx := r.Context()
	var config store.GlobalSettings
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		var err error
		config, err = tx.GlobalSettings(ctx)
		if err != nil {
			return err
		}
		if config.Revision != *input.Revision {
			return issue(409, "global_settings_changed", "全局设置已变更，请刷新后再编辑。")
		}
		if config.Values == input.Values {
			return nil
		}
		config.Values = input.Values
		config.Revision++
		return tx.SaveGlobalSettings(ctx, config)
	})
	if err != nil {
		report(w, err)
		return
	}
	settingsResponse(w, config)
}

func (a *app) requestLimits(w http.ResponseWriter, r *http.Request) (settings.Limits, bool) {
	config, err := a.db.GlobalSettings(r.Context())
	if err != nil {
		internal(w, err)
	}
	return config.Values, err == nil
}
