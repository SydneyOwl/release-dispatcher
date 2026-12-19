package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func validKind(kind string) bool { return kind == "client" || kind == "upload" }

func (a *app) listCredentials(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("kind")
	if !validKind(kind) {
		notFound(w)
		return
	}
	status := r.URL.Query().Get("status")
	if !oneOf(status, "", "active", "revoked") {
		problem(w, 400, "invalid_filters", "请检查凭据状态。")
		return
	}
	ctx := r.Context()
	offset := pageOffset(r)
	items, err := a.db.Credentials(ctx, p.Slug, kind, status, offset, 51)
	if err != nil {
		internal(w, err)
		return
	}
	var predecessors, active []string
	if kind == "upload" {
		for _, credential := range items {
			if credential.ReplacesID != "" {
				predecessors = append(predecessors, credential.ReplacesID)
			}
			if credential.Revoked == nil {
				active = append(active, credential.ID)
			}
		}
	}
	previous, err := a.db.RotationPredecessors(ctx, p.Slug, predecessors)
	if err != nil {
		internal(w, err)
		return
	}
	replacements, err := a.db.ActiveReplacements(ctx, p.Slug, active)
	if err != nil {
		internal(w, err)
		return
	}
	type row struct {
		store.Credential
		ReplacesName    string `json:"replacesName,omitempty"`
		RotationPending bool   `json:"rotationPending,omitempty"`
		ReplacementName string `json:"replacementName,omitempty"`
		ReplacementUsed bool   `json:"replacementUsed,omitempty"`
	}
	results := make([]row, 0, len(items))
	for _, credential := range items {
		item := row{Credential: credential}
		if old, ok := previous[credential.ReplacesID]; ok {
			item.ReplacesName = old.Name
			item.RotationPending = credential.Revoked == nil && old.Revoked == nil
		}
		if replacement, ok := replacements[credential.ID]; ok {
			item.ReplacementName = replacement.Name
			item.ReplacementUsed = replacement.LastUsed != nil
		}
		results = append(results, item)
	}
	writePage(w, results, offset)
}

func validNote(note string) bool {
	return utf8.RuneCountInString(note) <= 240 && !strings.ContainsRune(note, 0)
}

func parseCIPlatform(value *string, kind string) (string, error) {
	if value == nil {
		return "", nil
	}
	label := strings.TrimSpace(*value)
	if kind != "upload" || utf8.RuneCountInString(label) > 40 || strings.ContainsFunc(*value, unicode.IsControl) {
		return "", issue(400, "invalid_ci_platform", "CI 平台名称最多 40 个字符，不能包含控制字符，且仅适用于上传密钥。")
	}
	return label, nil
}

func credentialActivity(credential store.Credential, action string) store.Activity {
	event := webActivity(credential.Project, action, credential.Name)
	event.SubjectID = credential.ID
	return event
}

// The plaintext key belongs only to the creation response.
type issuedCredential struct {
	store.Credential
	Key string `json:"key"`
}

func newCredential(project, kind, name, note string) issuedCredential {
	key := newToken()
	return issuedCredential{store.Credential{
		ID: base64.RawURLEncoding.EncodeToString(randomBytes(18)), Project: project, Kind: kind,
		Name: name, Note: note, Digest: digestToken(key), Created: time.Now().Unix(),
	}, key}
}

func createWithActivity(ctx context.Context, tx *store.Store, credential store.Credential, action string) error {
	if err := tx.CreateCredential(ctx, credential); err != nil {
		return err
	}
	return tx.AddActivity(ctx, credentialActivity(credential, action))
}

func (a *app) createCredential(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("kind")
	if !validKind(kind) {
		notFound(w)
		return
	}
	var input struct {
		Name, Note, ReplacesID string
		CIPlatform             *string `json:"ciPlatform"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	name, note := strings.TrimSpace(input.Name), strings.TrimSpace(input.Note)
	if !validName(name) {
		problem(w, 400, "invalid_name", "名称应为 1–80 个字符。")
		return
	}
	if !validNote(note) || (input.ReplacesID != "" && kind != "upload") {
		problem(w, 400, "invalid_credential", "请检查备注（最多 240 个字符）及凭据类型。")
		return
	}
	platform, err := parseCIPlatform(input.CIPlatform, kind)
	if err != nil {
		report(w, err)
		return
	}
	credential := newCredential(p.Slug, kind, name, note)
	credential.CIPlatform, credential.ReplacesID = platform, input.ReplacesID
	ctx := r.Context()
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		action := "credential_created"
		if input.ReplacesID != "" {
			old, err := tx.Credential(ctx, p.Slug, kind, input.ReplacesID)
			if err != nil {
				return err
			}
			if old.Revoked != nil {
				return issue(409, "credential_revoked", "只能轮换生效中的凭据。")
			}
			if old.ReplacesID != "" {
				predecessor, err := tx.Credential(ctx, p.Slug, kind, old.ReplacesID)
				if err != nil {
					return err
				}
				if predecessor.Revoked == nil {
					return issue(409, "rotation_pending", "请先完成此 Key 的当前轮换。")
				}
			}
			if _, err := tx.ActiveReplacement(ctx, p.Slug, old.ID); !errors.Is(err, store.ErrNotFound) {
				if err != nil {
					return err
				}
				return issue(409, "rotation_pending", "此凭据已有替换 Key，请在新 Key 的记录中继续轮换。")
			}
			if input.CIPlatform == nil {
				credential.CIPlatform = old.CIPlatform
			}
			action = "rotation_started"
		}
		return createWithActivity(ctx, tx, credential.Credential, action)
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 201, credential)
}

func (a *app) createClientBatch(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	var input struct {
		Names []string `json:"names"`
		Note  string   `json:"note"`
	}
	if !decodeJSONLimit(w, r, &input, 128<<10) {
		return
	}
	if len(input.Names) < 1 || len(input.Names) > 100 {
		problem(w, 400, "invalid_batch_size", "每批可创建 1–100 个客户端。")
		return
	}
	note := strings.TrimSpace(input.Note)
	if !validNote(note) {
		problem(w, 400, "invalid_note", "备注最多 240 个字符。")
		return
	}
	seen := make(map[string]bool, len(input.Names))
	for i, raw := range input.Names {
		name := strings.TrimSpace(raw)
		if !validName(name) {
			problem(w, 400, "invalid_name", "名称应为 1–80 个字符。")
			return
		}
		if seen[name] {
			problem(w, 400, "duplicate_client_name", "同一批次的客户端名称不能重复。")
			return
		}
		seen[name] = true
		input.Names[i] = name
	}

	ctx := r.Context()
	items := make([]issuedCredential, len(input.Names))
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		// Check in the same transaction so a retried batch cannot issue a second set of keys.
		name, err := tx.ActiveClientName(ctx, p.Slug, input.Names)
		if err != nil {
			return err
		}
		if name != "" {
			return issue(409, "client_name_in_use", fmt.Sprintf("项目中已有启用的客户端「%s」，请修改名称或起始编号。", name))
		}
		for i, name := range input.Names {
			items[i] = newCredential(p.Slug, "client", name, note)
			if err := createWithActivity(ctx, tx, items[i].Credential, "credential_created"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 201, map[string]any{"items": items})
}

func (a *app) editCredential(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note       *string
		CIPlatform *string `json:"ciPlatform"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	var note string
	if input.Note != nil {
		note = strings.TrimSpace(*input.Note)
	}
	if !validNote(note) {
		problem(w, 400, "invalid_note", "备注最多 240 个字符。")
		return
	}
	kind := r.PathValue("kind")
	platform, err := parseCIPlatform(input.CIPlatform, kind)
	if err != nil {
		report(w, err)
		return
	}
	ctx := r.Context()
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		credential, err := tx.Credential(ctx, r.PathValue("project"), kind, r.PathValue("id"))
		if err != nil {
			return err
		}
		if credential.HiddenAt != nil {
			return store.ErrNotFound
		}
		updatedNote, updatedPlatform := note, credential.CIPlatform
		if input.Note == nil && input.CIPlatform != nil {
			updatedNote = credential.Note
		}
		if input.CIPlatform != nil {
			updatedPlatform = platform
		}
		if credential.Note == updatedNote && credential.CIPlatform == updatedPlatform {
			return nil
		}
		credential.Note, credential.CIPlatform = updatedNote, updatedPlatform
		if err := tx.UpdateCredentialSettings(ctx, credential); err != nil {
			return err
		}
		return tx.AddActivity(ctx, credentialActivity(credential, "credential_edited"))
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *app) revokeCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		credential, err := tx.Credential(ctx, r.PathValue("project"), r.PathValue("kind"), r.PathValue("id"))
		if err != nil || credential.Revoked != nil {
			return err
		}
		return revokeWithActivity(ctx, tx, credential, "credential_revoked")
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *app) hideCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		credential, err := tx.Credential(ctx, r.PathValue("project"), r.PathValue("kind"), r.PathValue("id"))
		if err != nil || credential.HiddenAt != nil {
			return err
		}
		if credential.Revoked == nil {
			return issue(409, "credential_active", "请先撤销凭据再删除。")
		}
		event := credentialActivity(credential, "credential_hidden")
		if err := tx.HideCredential(ctx, credential, event.At); err != nil {
			return err
		}
		return tx.AddActivity(ctx, event)
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func revokeWithActivity(ctx context.Context, tx *store.Store, credential store.Credential, action string) error {
	event := credentialActivity(credential, action)
	if err := tx.RevokeCredential(ctx, credential.Project, credential.Kind, credential.ID, event.At); err != nil {
		return err
	}
	return tx.AddActivity(ctx, event)
}

func (a *app) completeRotation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		project := r.PathValue("project")
		next, err := tx.Credential(ctx, project, "upload", r.PathValue("id"))
		if err != nil {
			return err
		}
		if next.ReplacesID == "" || next.Revoked != nil {
			return issue(409, "rotation_unavailable", "没有可完成的轮换。")
		}
		old, err := tx.Credential(ctx, project, "upload", next.ReplacesID)
		if err != nil || old.Revoked != nil {
			return err
		}
		if next.LastUsed == nil {
			return issue(409, "replacement_unused", "新 Key 尚未成功上传，请先验证工作流。")
		}
		return revokeWithActivity(ctx, tx, old, "rotation_completed")
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *app) authorizeProject(w http.ResponseWriter, r *http.Request, kind string) (project, store.Credential, []byte, bool) {
	token := bearer(r)
	if token == "" {
		invalidKey(w)
		return project{}, store.Credential{}, nil, false
	}
	ctx := r.Context()
	slug := r.PathValue("project")
	digest := digestToken(token)
	credential, err := a.db.ActiveCredential(ctx, slug, kind, digest)
	switch {
	case errors.Is(err, store.ErrNotFound):
		invalidKey(w)
	case err != nil:
		internal(w, err)
	}
	if err != nil {
		return project{}, store.Credential{}, nil, false
	}
	p, err := a.db.Project(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		invalidKey(w)
	} else if err != nil {
		internal(w, err)
	}
	return p, credential, digest, err == nil
}
