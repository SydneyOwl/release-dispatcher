package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/SydneyOwl/release-dispatcher/internal/scriptcheck"
	"github.com/SydneyOwl/release-dispatcher/internal/settings"
	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func builtinAvailable(p project) bool {
	target, _ := store.LookupReleaseTarget(p.Target)
	return target.Platform == "kindle" || target.Platform == "android" || target.Platform == "esp32"
}

func usesBuiltinCheck(p project, manual bool) bool {
	return builtinAvailable(p) && (!p.SkipArtifactChecks || (manual && p.ArtifactScriptSHA == ""))
}

// A draft's recorded check must match the enabled checks and exact Lua source.
func artifactPolicy(p project, manual bool) string {
	policy := ""
	if usesBuiltinCheck(p, manual) {
		policy = p.Target
		target, _ := store.LookupReleaseTarget(p.Target)
		if target.Platform == "android" {
			policy += ":" + p.APKPackage + ":" + p.APKCertificate
		}
	}
	if p.ArtifactScriptSHA != "" {
		if policy != "" {
			policy += "|"
		}
		policy += "lua:" + p.ArtifactScriptSHA
	}
	return policy
}

func (a *app) verifyArtifact(ctx context.Context, p project, v *release, path string, manual bool, limits settings.Limits) error {
	v.ArtifactCheck = ""
	check := artifactPolicy(p, manual)
	if check == "" {
		return nil
	}
	target, _ := store.LookupReleaseTarget(p.Target)
	if usesBuiltinCheck(p, manual) {
		if err := verifyBuiltinArtifact(ctx, p, *v, path, target); err != nil {
			return err
		}
	}
	if p.ArtifactScriptSHA != "" {
		source, err := a.db.ArtifactScript(ctx, p.Slug, p.ArtifactScriptSHA)
		if errors.Is(err, store.ErrNotFound) {
			return issue(409, "artifact_settings_changed", "校验脚本已变更，请重新校验。")
		}
		if err != nil {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		name := v.ArtifactName
		if name == "" {
			name = artifactDownloadName(p, *v)
		}
		metadata := scriptcheck.Artifact{Name: name, Project: p.Slug, Target: p.Target, Platform: target.Platform,
			Architecture: target.Architecture, Tag: v.Tag, Build: v.Build, Size: v.Size, SHA256: v.Digest, MD5: v.MD5}
		if err := scriptcheck.CheckArtifact(ctx, limits, source, metadata, file); err != nil {
			return issue(422, "artifact_script_rejected", err.Error())
		}
	}
	v.ArtifactCheck = check
	return nil
}

func verifyBuiltinArtifact(ctx context.Context, p project, v release, path string, target store.ReleaseTarget) error {
	switch target.Platform {
	case "kindle":
		if len(p.PublicKey) != ed25519.PublicKeySize {
			return issue(409, "signing_required", "请先生成项目签名密钥，再用公钥编译 Kindle 产物。")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return validateKindle(data, v.Tag, p.PublicKey)
	case "android":
		return validateAPK(ctx, path, p, v, target.AndroidABI)
	case "esp32":
		return validateESP32(path, target.ESPChipID)
	default:
		return issue(400, "builtin_check_unavailable", "此平台可以使用自定义脚本校验产物。")
	}
}

func (a *app) verifyStoredArtifact(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	var input struct{ SHA256 string }
	if !decodeJSON(w, r, &input) {
		return
	}
	ctx := r.Context()
	v, err := a.db.Release(ctx, p.Slug, r.PathValue("tag"))
	if err != nil {
		report(w, err)
		return
	}
	if v.Size == 0 {
		problem(w, 409, "artifact_missing", "请先上传产物。")
		return
	}
	if input.SHA256 != v.Digest {
		problem(w, 409, "artifact_changed", "产物已变更，请刷新后重试。")
		return
	}
	if artifactPolicy(p, true) == "" {
		problem(w, 409, "artifact_script_required", "请先在项目设置上传校验脚本。")
		return
	}
	target, _ := store.LookupReleaseTarget(p.Target)
	if target.Platform == "android" && usesBuiltinCheck(p, true) {
		if err := requireAPKIdentity(p); err != nil {
			report(w, err)
			return
		}
	}
	if !a.uploadSlot(w) {
		return
	}
	defer func() { <-a.uploadSlots }()
	limits, ok := a.requestLimits(w, r)
	if !ok {
		return
	}
	if !a.artifactAvailable(v) {
		problem(w, 409, "artifact_unavailable", "已保存的产物缺失或大小不符。")
		return
	}
	path := filepath.Join(a.dir, v.Digest)
	md5, err := verifyStoredDigest(path, v)
	if err != nil {
		report(w, err)
		return
	}
	v.MD5 = md5
	if err := a.verifyArtifact(ctx, p, &v, path, true, limits); err != nil {
		report(w, err)
		return
	}
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		current, err := tx.Project(ctx, p.Slug)
		if err != nil {
			return err
		}
		if target.Platform == "kindle" && usesBuiltinCheck(p, true) && !bytes.Equal(current.PublicKey, p.PublicKey) {
			return signingChanged()
		}
		if artifactPolicy(current, true) != v.ArtifactCheck {
			return issue(409, "artifact_settings_changed", "校验设置已变更，请重新校验。")
		}
		latest, err := tx.Release(ctx, v.Project, v.Tag)
		if err != nil {
			return err
		}
		if latest.Digest != v.Digest || latest.DraftRevision != v.DraftRevision {
			return issue(409, "artifact_changed", "产物或草稿已变更，请刷新后重试。")
		}
		return tx.SetArtifactCheck(ctx, v)
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// verifyStoredDigest returns MD5 after checking the recorded SHA-256 and size.
func verifyStoredDigest(path string, v release) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	content, err := copyArtifact(io.Discard, io.LimitReader(file, v.Size+1))
	if err != nil {
		return "", err
	}
	if content.size != v.Size || content.digest != v.Digest {
		return "", issue(409, "artifact_digest_mismatch", "已保存的产物与发布记录的 SHA-256 不符。")
	}
	return content.md5, nil
}
