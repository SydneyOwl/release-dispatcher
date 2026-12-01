package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"github.com/SydneyOwl/release-dispatcher/internal/scriptcheck"
	"github.com/SydneyOwl/release-dispatcher/internal/settings"
	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

type artifactScriptChange struct {
	Source         *string `json:"source"`
	ExpectedSHA256 *string `json:"expectedSHA256"`
}

func (a *app) getArtifactScript(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	if p.ArtifactScriptSHA == "" {
		notFound(w)
		return
	}
	source, err := a.db.ArtifactScript(r.Context(), p.Slug, p.ArtifactScriptSHA)
	if err != nil {
		report(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=validation.lua")
	_, _ = io.WriteString(w, source)
}

func (a *app) setArtifactScript(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	limits, ok := a.requestLimits(w, r)
	if !ok {
		return
	}
	var input artifactScriptChange
	if !decodeJSONLimit(w, r, &input, 6*limits.ScriptSourceBytes()+4096) {
		return
	}
	if !input.valid(w) {
		return
	}
	if *input.ExpectedSHA256 != p.ArtifactScriptSHA {
		report(w, artifactScriptChanged())
		return
	}
	source := *input.Source
	digest, ok := a.checkArtifactScript(w, r, limits, source, p.ArtifactScriptSHA)
	if !ok {
		return
	}
	if digest == p.ArtifactScriptSHA {
		jsonResponse(w, 200, describeProject(p))
		return
	}
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		if err := saveArtifactScript(ctx, tx, &p, source, digest); err != nil {
			return err
		}
		current, err := tx.Project(ctx, p.Slug)
		p = current
		return err
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, describeProject(p))
}

func (input artifactScriptChange) valid(w http.ResponseWriter) bool {
	if input.Source != nil && input.ExpectedSHA256 != nil {
		return true
	}
	problem(w, 400, "invalid_script", "请提交脚本内容和当前脚本指纹。")
	return false
}

func artifactScriptChanged() error {
	return issue(409, "artifact_script_changed", "校验脚本已变更，请刷新项目设置。")
}

func (a *app) checkArtifactScript(w http.ResponseWriter, r *http.Request, limits settings.Limits, source, currentDigest string) (string, bool) {
	if source == "" {
		return "", true
	}
	hash := sha256.Sum256([]byte(source))
	digest := hex.EncodeToString(hash[:])
	if digest == currentDigest {
		return digest, true
	}
	if !a.uploadSlot(w) {
		return "", false
	}
	defer func() { <-a.uploadSlots }()
	if err := scriptcheck.CheckSource(r.Context(), limits, source); err != nil {
		problem(w, 422, "invalid_artifact_script", err.Error())
		return "", false
	}
	return digest, true
}

func saveArtifactScript(ctx context.Context, tx *store.Store, p *project, source, digest string) error {
	if digest == p.ArtifactScriptSHA {
		return nil
	}
	changed, err := tx.UpdateArtifactScript(ctx, p.Slug, p.ArtifactScriptSHA, source, digest)
	if err != nil {
		return err
	}
	if !changed {
		return artifactScriptChanged()
	}
	p.ArtifactScriptSHA = digest
	event := "artifact_script_updated"
	if source == "" {
		event = "artifact_script_removed"
	}
	return tx.AddActivity(ctx, webActivity(p.Slug, event, p.Slug))
}
