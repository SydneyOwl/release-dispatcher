package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

type artifactSnapshot struct {
	Tag        string           `json:"tag"`
	Build      int              `json:"build"`
	Size       int64            `json:"size"`
	Format     string           `json:"format"`
	Warning    string           `json:"warning,omitempty"`
	EntryCount int              `json:"entryCount"`
	Groups     map[string]int64 `json:"groups,omitempty"`
	APK        *apkAnalysis     `json:"apk,omitempty"`
	ELF        *elfAnalysis     `json:"elf,omitempty"`
	items      artifactLayout
}

func (a *app) analyzeArtifact(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	v, err := a.db.Release(ctx, p.Slug, r.PathValue("tag"))
	if err != nil {
		report(w, err)
		return
	}
	if expected := r.URL.Query().Get("sha256"); expected != "" && expected != v.Digest {
		problem(w, 409, "artifact_changed", "产物已变更，请刷新版本详情。")
		return
	}
	if !a.artifactAvailable(v) {
		problem(w, 409, "artifact_unavailable", "当前版本的产物无法读取。")
		return
	}
	var base release
	if tag := strings.TrimSpace(r.URL.Query().Get("base")); tag != "" {
		if !tagPattern.MatchString(tag) || tag == v.Tag {
			problem(w, 400, "invalid_baseline", "请输入同项目中另一个版本的 Tag。")
			return
		}
		base, err = a.db.Release(ctx, p.Slug, tag)
	} else {
		base, err = a.db.PreviousArtifactRelease(ctx, p.Slug, v.Build)
		if errors.Is(err, store.ErrNotFound) {
			err = nil
		}
	}
	if err != nil {
		report(w, err)
		return
	}
	if !a.analysis.TryLock() {
		w.Header().Set("Retry-After", "5")
		problem(w, 429, "analysis_busy", "正在分析另一个产物，请稍后重试。")
		return
	}
	defer a.analysis.Unlock()

	target, _ := store.LookupReleaseTarget(p.Target)
	android := target.Platform == "android"
	current := a.inspectArtifact(ctx, v, android)
	var baseline *artifactSnapshot
	if base.Tag != "" {
		previous := a.inspectArtifact(ctx, base, android)
		baseline = &previous
	}
	if ctx.Err() != nil {
		return
	}
	compared := baseline != nil && current.Format == baseline.Format && current.items != nil && baseline.items != nil
	var previousItems artifactLayout
	if compared {
		previousItems = baseline.items
	}
	entries := artifactChanges(current.items, previousItems)
	jsonResponse(w, 200, struct {
		Current  artifactSnapshot      `json:"current"`
		Baseline *artifactSnapshot     `json:"baseline"`
		Compared bool                  `json:"compared"`
		Total    int                   `json:"total"`
		Entries  []artifactEntryChange `json:"entries"`
	}{current, baseline, compared, len(entries), entries[:min(len(entries), 30)]})
}

func (a *app) inspectArtifact(ctx context.Context, v release, android bool) artifactSnapshot {
	info := artifactSnapshot{Tag: v.Tag, Build: v.Build, Size: v.Size, Format: "file"}
	if !a.artifactAvailable(v) {
		info.Warning = "此版本的产物缺失或大小不符。"
		return info
	}
	path := filepath.Join(a.dir, v.Digest)
	file, err := os.Open(path)
	if err != nil {
		info.Warning = "此版本的产物无法读取。"
		return info
	}
	defer file.Close()
	var magic [4]byte
	_, _ = file.ReadAt(magic[:], 0)
	reader := &metadataReader{ctx: ctx, file: file, remaining: 8 << 20}
	switch {
	case string(magic[:]) == "\x7fELF":
		inspectELF(reader, &info)
	case android || strings.EqualFold(filepath.Ext(v.ArtifactName), ".apk"):
		inspectZIP(ctx, reader, path, &info, true)
	case string(magic[:2]) == "PK" || strings.EqualFold(filepath.Ext(v.ArtifactName), ".zip"):
		inspectZIP(ctx, reader, path, &info, false)
	}
	info.EntryCount = len(info.items)
	return info
}
