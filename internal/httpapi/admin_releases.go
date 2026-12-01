package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

type releaseRow struct {
	release
	Check string `json:"check"`
}

func checkStatus(p project, v release) string {
	switch {
	case v.Size == 0:
		return "missing"
	case v.ArtifactCheck != "" && (v.Published != nil || v.ArtifactCheck == artifactPolicy(p, true)):
		return "verified"
	case v.Published != nil, artifactPolicy(p, false) == "":
		return "skipped"
	default:
		return "required"
	}
}

func (a *app) listReleases(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	filter := store.ReleaseFilter{
		Search: strings.TrimSpace(query.Get("q")), Status: query.Get("status"),
		Source: query.Get("source"), Sort: query.Get("sort"),
	}
	if len(filter.Search) > 80 || !oneOf(filter.Status, "", "draft", "available", "withdrawn") ||
		!oneOf(filter.Source, "", "web", "actions") || !oneOf(filter.Sort, "", "build-asc", "created") {
		problem(w, 400, "invalid_filters", "请检查版本筛选条件。")
		return
	}
	offset := pageOffset(r)
	rows, err := a.db.Releases(r.Context(), p.Slug, filter, offset, 51)
	if err != nil {
		internal(w, err)
		return
	}
	items := make([]releaseRow, len(rows))
	for i, v := range rows {
		items[i] = releaseRow{v, checkStatus(p, v)}
	}
	writePage(w, items, offset)
}

func oneOf(value string, allowed ...string) bool {
	for _, item := range allowed {
		if item == value {
			return true
		}
	}
	return false
}

type blocker struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func releaseBlockers(ctx context.Context, db *store.Store, p project, v release) ([]blocker, error) {
	if p.ArchivedAt != nil {
		return []blocker{{"project_archived", archivedProjectMessage}}, nil
	}
	blocks := make([]blocker, 0, 4)
	if v.Size == 0 {
		blocks = append(blocks, blocker{"artifact_missing", "请先上传产物。"})
	}
	if len(p.PublicKey) == 0 {
		blocks = append(blocks, blocker{"signing_required", "请先生成项目签名密钥。"})
	}
	if checkStatus(p, v) == "required" {
		blocks = append(blocks, blocker{"artifact_check_required", "产物尚未通过当前设置的校验，请手动校验或重新上传。"})
	}
	highest, err := db.HighestPublishedBuild(ctx, p.Slug)
	if err != nil {
		return nil, err
	}
	if v.Build <= highest {
		blocks = append(blocks, blocker{"build_too_low", fmt.Sprintf("构建号必须高于已发布过的最高构建号 %d。", highest)})
	}
	return blocks, nil
}

func (a *app) releaseDetail(w http.ResponseWriter, r *http.Request) {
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
	blocks := []blocker{}
	if v.Published == nil {
		blocks, err = releaseBlockers(ctx, a.db, p, v)
		if err != nil {
			report(w, err)
			return
		}
		if v.Size > 0 && !a.artifactAvailable(v) {
			blocks = append(blocks, blocker{"artifact_unavailable", "产物文件无法读取，请重新上传。"})
		}
	}
	var baselineTags []string
	if v.Size > 0 {
		baselineTags, err = a.db.ArtifactBaselineTags(ctx, p.Slug, v.Tag)
		if err != nil {
			internal(w, err)
			return
		}
	}
	jsonResponse(w, 200, struct {
		releaseRow
		Blockers             []blocker `json:"blockers"`
		ArtifactBaselineTags []string  `json:"artifactBaselineTags,omitempty"`
	}{releaseRow{v, checkStatus(p, v)}, blocks, baselineTags})
}

func (a *app) artifactAvailable(v release) bool {
	if !digestPattern.MatchString(v.Digest) {
		return false
	}
	info, err := os.Stat(filepath.Join(a.dir, v.Digest))
	return err == nil && info.Mode().IsRegular() && info.Size() == v.Size
}

func draftChanged() error {
	return issue(409, "draft_changed", "草稿已变更，请刷新后重试。")
}

func (a *app) editDraft(w http.ResponseWriter, r *http.Request) {
	a.changeDraft(w, r, false)
}

func (a *app) deleteDraft(w http.ResponseWriter, r *http.Request) {
	a.changeDraft(w, r, true)
}

func (a *app) changeDraft(w http.ResponseWriter, r *http.Request, remove bool) {
	var input struct {
		Notes         string  `json:"notes"`
		DraftRevision *string `json:"draftRevision"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	notes := strings.TrimSpace(input.Notes)
	if utf8.RuneCountInString(notes) > 400 || strings.ContainsRune(notes, 0) {
		problem(w, 400, "invalid_notes", "更新说明最多 400 个字符。")
		return
	}
	ctx := r.Context()
	var removed string
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		v, err := tx.Release(ctx, r.PathValue("project"), r.PathValue("tag"))
		if err != nil {
			return err
		}
		if v.Published != nil {
			return issue(409, "immutable_release", "只能修改或删除草稿。")
		}
		if input.DraftRevision == nil || v.DraftRevision != *input.DraftRevision {
			return draftChanged()
		}
		if remove {
			if err := tx.DeleteDraft(ctx, v); err != nil {
				return err
			}
			removed = v.Digest
			event := releaseActivity(v, "draft_deleted", store.Credential{})
			event.Tag = ""
			return tx.AddActivity(ctx, event)
		}
		if v.Notes == notes {
			return nil
		}
		previous := v.DraftRevision
		v.Notes, v.DraftRevision = notes, newToken()
		if err := tx.EditDraft(ctx, v, previous); err != nil {
			return err
		}
		return tx.AddActivity(ctx, releaseActivity(v, "draft_edited", store.Credential{}))
	})
	if err != nil {
		report(w, err)
		return
	}
	if removed != "" {
		a.removeUnreferencedArtifacts(context.WithoutCancel(ctx), []string{removed})
	}
	w.WriteHeader(204)
}

func (a *app) adminDownload(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	v, err := a.db.Release(r.Context(), p.Slug, r.PathValue("tag"))
	if err != nil {
		report(w, err)
		return
	}
	if v.Size == 0 {
		notFound(w)
		return
	}
	a.serveArtifact(w, r, p, v)
}

func nextAfterWithdrawal(ctx context.Context, db *store.Store, v release) (*releaseReference, error) {
	p, err := db.Project(ctx, v.Project)
	if err != nil || p.ArchivedAt != nil {
		return nil, err
	}
	next, err := db.NextAvailable(ctx, v.Project, v.Tag)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return reference(next), nil
}

func (a *app) withdrawalPreview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := a.db.Release(ctx, r.PathValue("project"), r.PathValue("tag"))
	if err != nil {
		report(w, err)
		return
	}
	if v.Published == nil || v.Withdrawn != nil {
		problem(w, 409, "release_unavailable", "只有在架版本可以下架。")
		return
	}
	next, err := nextAfterWithdrawal(ctx, a.db, v)
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, struct {
		Next *releaseReference `json:"next"`
	}{next})
}

func (a *app) withdrawRelease(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Reason          string  `json:"reason"`
		ExpectedNextTag *string `json:"expectedNextTag"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &input) {
		return
	}
	reason := strings.TrimSpace(input.Reason)
	if utf8.RuneCountInString(reason) > 240 || strings.ContainsRune(reason, 0) {
		problem(w, 400, "invalid_withdrawal_reason", "下架原因最多 240 个字符。")
		return
	}
	ctx := r.Context()
	var v release
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		var err error
		v, err = tx.Release(ctx, r.PathValue("project"), r.PathValue("tag"))
		if err != nil {
			return err
		}
		if v.Published == nil {
			return issue(409, "release_unpublished", "只有已发布的版本可以下架。")
		}
		if v.Withdrawn != nil {
			return nil
		}
		if input.ExpectedNextTag != nil {
			next, err := nextAfterWithdrawal(ctx, tx, v)
			if err != nil {
				return err
			}
			tag := ""
			if next != nil {
				tag = next.Tag
			}
			if tag != *input.ExpectedNextTag {
				return issue(409, "withdrawal_preview_changed", "下架后的可用版本已变更，请重新查看预览。")
			}
		}
		now := time.Now().Unix()
		v.Withdrawn, v.WithdrawalReason = &now, reason
		if err := tx.Withdraw(ctx, v); err != nil {
			return err
		}
		return tx.AddActivity(ctx, releaseActivity(v, "release_withdrawn", store.Credential{}))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, v)
}
