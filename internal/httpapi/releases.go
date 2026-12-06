package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const maxAndroidBuild = 2_100_000_000

type release = store.Release

var tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$`)

func releaseBuild(p project, tag string, build int) (int, error) {
	parts := tagPattern.FindStringSubmatch(tag)
	if parts == nil {
		return 0, issue(400, "invalid_tag", "Tag 必须为 vMAJOR.MINOR.PATCH，每段为 0–999。")
	}
	target, _ := store.LookupReleaseTarget(p.Target)
	if target.Platform == "android" {
		if build < 1 || build > maxAndroidBuild {
			return 0, issue(400, "invalid_build", "请输入有效的 Android versionCode。")
		}
		return build, nil
	}
	result := 0
	for _, part := range parts[1:] {
		value, _ := strconv.Atoi(part)
		result = result*1000 + value
	}
	return result, nil
}

func (a *app) createRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	var input struct {
		Tag, Notes string
		Build      int
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	build, err := releaseBuild(p, input.Tag, input.Build)
	if err != nil {
		report(w, err)
		return
	}
	notes := strings.TrimSpace(input.Notes)
	if utf8.RuneCountInString(notes) > 400 || strings.ContainsRune(notes, 0) {
		problem(w, 400, "invalid_notes", "更新说明最多 400 个字符。")
		return
	}
	v := release{Project: p.Slug, Tag: input.Tag, Build: build, Notes: notes, Created: time.Now().Unix(), Source: "web", DraftRevision: newToken()}
	ctx := r.Context()
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		created, err := tx.CreateRelease(ctx, v)
		if err != nil {
			return err
		}
		if !created {
			return issue(409, "release_exists", "此 Tag 或构建号已存在。")
		}
		return tx.AddActivity(ctx, releaseActivity(v, "draft_created", store.Credential{}))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 201, v)
}

type envelope struct {
	Manifest  []byte `json:"manifest"`
	Signature []byte `json:"signature"`
}

type signedManifest struct {
	Schema  int    `json:"schema"`
	Project string `json:"project"`
	Target  string `json:"target"`
	Tag     string `json:"tag"`
	Build   int    `json:"build"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Notes   string `json:"notes,omitempty"`
}

func (a *app) signRelease(ctx context.Context, tx *store.Store, v release, staged *stagedArtifact, expected project) (release, error) {
	if v.Withdrawn != nil {
		return v, withdrawnRelease()
	}
	p, err := tx.Project(ctx, v.Project)
	if err != nil {
		return v, err
	}
	if p.ArchivedAt != nil {
		return v, archivedProject()
	}
	if v.Published != nil {
		return v, nil
	}
	if len(p.PublicKey) != 0 && !bytes.Equal(expected.PublicKey, p.PublicKey) {
		return v, signingChanged()
	}
	if artifactPolicy(p, false) != artifactPolicy(expected, false) {
		return v, issue(409, "artifact_settings_changed", "校验设置已变更，请重新发布。")
	}
	blockers, err := releaseBlockers(ctx, tx, p, v)
	if err != nil {
		return v, err
	}
	if len(blockers) > 0 {
		return v, issue(409, blockers[0].Code, blockers[0].Message)
	}
	sealed, err := tx.PrivateKey(ctx, p.Slug)
	if err != nil {
		return v, err
	}
	if len(sealed) == 0 {
		return v, issue(409, "signing_required", "请先生成项目签名密钥。")
	}
	seed, err := a.unseal(sealed, "project-"+p.Slug)
	if err != nil {
		return v, err
	}
	if len(seed) != ed25519.SeedSize {
		return v, errors.New("invalid stored signing key")
	}
	if staged != nil {
		if err := a.persist(*staged); err != nil {
			return v, err
		}
	}
	// The blob is durable before the database transaction makes it visible.
	if !a.artifactAvailable(v) {
		return v, issue(409, "artifact_unavailable", "产物文件无法读取，请重新上传。")
	}
	manifest, err := json.Marshal(signedManifest{1, p.Slug, p.Target, v.Tag, v.Build, v.Size, v.Digest, v.Notes})
	if err != nil {
		return v, err
	}
	v.Manifest = manifest
	v.Signature = ed25519.Sign(ed25519.NewKeyFromSeed(seed), manifest)
	now := time.Now().Unix()
	v.Published = &now
	v.SigningFingerprint, v.DraftRevision = signingFingerprint(p.PublicKey), ""
	return v, tx.Publish(ctx, v)
}

type artifactContent struct {
	size        int64
	digest, md5 string
}

type stagedArtifact struct {
	path, name string
	artifactContent
}

func copyArtifact(dst io.Writer, src io.Reader) (artifactContent, error) {
	sha := sha256.New()
	checksum := md5.New()
	size, err := io.Copy(io.MultiWriter(dst, sha, checksum), src)
	if err != nil {
		return artifactContent{}, err
	}
	return artifactContent{size: size, digest: hex.EncodeToString(sha.Sum(nil)), md5: hex.EncodeToString(checksum.Sum(nil))}, nil
}

func (a *app) stageArtifact(w http.ResponseWriter, r *http.Request, limit int64) (stagedArtifact, error) {
	var staged stagedArtifact
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/octet-stream" || r.Header.Get("Content-Encoding") != "" {
		return staged, issue(415, "invalid_content_type", "请上传原始产物文件。")
	}
	name, err := url.PathUnescape(r.Header.Get("X-Artifact-Filename"))
	if err != nil || len(name) > 255 || !utf8.ValidString(name) || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\:") || strings.ContainsFunc(name, unicode.IsControl) {
		return staged, issue(400, "invalid_artifact_filename", "产物文件名须为不含路径的有效 UTF-8 文件名。")
	}
	if r.ContentLength > limit {
		return staged, issue(413, "artifact_too_large", "产物超过全局设置中的上传大小上限。")
	}
	file, err := os.CreateTemp(a.dir, ".upload-")
	if err != nil {
		return staged, err
	}
	defer file.Close()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(file.Name())
		}
	}()
	content, err := copyArtifact(file, http.MaxBytesReader(w, r.Body, limit))
	var overflow *http.MaxBytesError
	switch {
	case errors.As(err, &overflow):
		return staged, issue(413, "artifact_too_large", "产物超过全局设置中的上传大小上限。")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return staged, issue(400, "incomplete_upload", "上传中断，请重试。")
	case err != nil:
		return staged, err
	case content.size == 0:
		return staged, issue(400, "empty_artifact", "产物不能为空。")
	}
	if err := file.Sync(); err != nil {
		return staged, err
	}
	ok = true
	return stagedArtifact{path: file.Name(), name: name, artifactContent: content}, nil
}

func (a *app) persist(staged stagedArtifact) error {
	path := filepath.Join(a.dir, staged.digest)
	if err := os.Link(staged.path, path); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			return statErr
		}
		if !info.Mode().IsRegular() || info.Size() != staged.size {
			return errors.New("stored artifact conflicts with uploaded content")
		}
	}
	return store.SyncDir(a.dir)
}

func (a *app) uploadSlot(w http.ResponseWriter) bool {
	select {
	case a.uploadSlots <- struct{}{}:
		return true
	default:
		w.Header().Set("Retry-After", "10")
		problem(w, 429, "upload_busy", "正在处理其他上传，请稍后重试。")
		return false
	}
}

func (a *app) uploadDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok || !a.uploadSlot(w) {
		return
	}
	defer func() { <-a.uploadSlots }()
	ctx := r.Context()
	tag := r.PathValue("tag")
	v, err := a.db.Release(ctx, p.Slug, tag)
	if err != nil {
		report(w, err)
		return
	}
	if v.Published != nil {
		problem(w, 409, "immutable_release", "已发布的产物无法替换。")
		return
	}
	expected := r.Header.Get("If-Match")
	if expected != strconv.Quote(v.Digest) || (r.Header.Get("X-Draft-Revision") != "" && r.Header.Get("X-Draft-Revision") != v.DraftRevision) {
		problem(w, 409, "artifact_changed", "草稿产物已变更，请刷新后重试。")
		return
	}
	limits, ok := a.requestLimits(w, r)
	if !ok {
		return
	}
	staged, err := a.stageArtifact(w, r, limits.ArtifactUploadBytes())
	if err != nil {
		a.recordRejectedArtifact(ctx, v, store.Credential{}, err)
		report(w, err)
		return
	}
	defer os.Remove(staged.path)
	replaced := v.Digest
	v.Digest, v.MD5, v.Size, v.ArtifactName = staged.digest, staged.md5, staged.size, staged.name
	v.CIPlatform = ""
	v.GitHubArtifact = nil
	if err := a.verifyArtifact(ctx, p, &v, staged.path, false, limits); err != nil {
		a.recordRejectedArtifact(ctx, v, store.Credential{}, err)
		report(w, err)
		return
	}
	previousRevision := v.DraftRevision
	now := time.Now().Unix()
	v.UploadedAt, v.DraftRevision = &now, newToken()
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		current, err := tx.Project(ctx, p.Slug)
		if err != nil {
			return err
		}
		if !bytes.Equal(p.PublicKey, current.PublicKey) {
			return signingChanged()
		}
		if artifactPolicy(p, false) != artifactPolicy(current, false) {
			return issue(409, "artifact_settings_changed", "校验设置已变更，请重新上传产物。")
		}
		changed, err := tx.SetDraftArtifact(ctx, v, previousRevision)
		if err != nil {
			return err
		}
		if !changed {
			return issue(409, "artifact_changed", "草稿产物已变更，请刷新后重试。")
		}
		if err := a.persist(staged); err != nil {
			return err
		}
		return tx.AddActivity(ctx, releaseActivity(v, "artifact_uploaded", store.Credential{}))
	})
	if err != nil {
		report(w, err)
		return
	}
	if replaced != "" && replaced != v.Digest {
		a.removeUnreferencedArtifacts(context.WithoutCancel(ctx), []string{replaced})
	}
	jsonResponse(w, 200, v)
}

func (a *app) publishDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	var input struct {
		SHA256        string
		DraftRevision *string
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	ctx := r.Context()
	var v release
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		draft, err := tx.Release(ctx, p.Slug, r.PathValue("tag"))
		if err != nil {
			return err
		}
		if draft.Digest != input.SHA256 {
			return issue(409, "artifact_changed", "草稿产物已变更，请刷新后重试。")
		}
		if draft.Published == nil && input.DraftRevision != nil && *input.DraftRevision != draft.DraftRevision {
			return draftChanged()
		}
		v, err = a.signRelease(ctx, tx, draft, nil, p)
		if err != nil || draft.Published != nil {
			return err
		}
		return tx.AddActivity(ctx, releaseActivity(v, "release_published", store.Credential{}))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, v)
}

func withdrawnRelease() error {
	return issue(409, "release_withdrawn", "此版本已下架，请使用新的 Tag 和更高的构建号。")
}

func releaseCIPlatform(credential store.Credential, artifact *store.GitHubArtifact) string {
	if credential.CIPlatform == "" && artifact != nil {
		return "GitHub Actions"
	}
	return credential.CIPlatform
}

func (a *app) publishCI(w http.ResponseWriter, r *http.Request) {
	p, credential, digest, ok := a.authorizeProject(w, r, "upload")
	if !ok {
		return
	}
	if p.ArchivedAt != nil {
		report(w, archivedProject())
		return
	}
	if len(p.PublicKey) == 0 {
		problem(w, 409, "signing_required", "请先生成项目签名密钥。")
		return
	}
	tag := r.PathValue("tag")
	requestedBuild, _ := strconv.Atoi(r.Header.Get("X-Release-Build"))
	build, err := releaseBuild(p, tag, requestedBuild)
	if err != nil {
		report(w, err)
		return
	}
	githubArtifact, err := githubArtifactFromHeaders(r.Header)
	if err != nil {
		report(w, err)
		return
	}
	if !a.uploadSlot(w) {
		return
	}
	defer func() { <-a.uploadSlots }()
	limits, ok := a.requestLimits(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	v := release{Project: p.Slug, Tag: tag, Build: build, Created: time.Now().Unix(), Source: "actions", GitHubArtifact: githubArtifact,
		CIPlatform: releaseCIPlatform(credential, githubArtifact)}
	staged, err := a.stageArtifact(w, r, limits.ArtifactUploadBytes())
	if err != nil {
		a.recordRejectedArtifact(ctx, v, credential, err)
		report(w, err)
		return
	}
	defer os.Remove(staged.path)
	uploadedAt := time.Now().Unix()
	v.Digest, v.MD5, v.Size, v.ArtifactName, v.UploadedAt = staged.digest, staged.md5, staged.size, staged.name, &uploadedAt
	existing, err := a.db.Release(ctx, p.Slug, tag)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		internal(w, err)
		return
	}
	// Retries of an immutable release are checked against its recorded build and digest below.
	if existing.Published == nil {
		if err := a.verifyArtifact(ctx, p, &v, staged.path, false, limits); err != nil {
			a.recordRejectedArtifact(ctx, v, credential, err)
			report(w, err)
			return
		}
	}
	status := http.StatusCreated
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		currentCredential, err := tx.ActiveCredential(ctx, p.Slug, "upload", digest)
		if errors.Is(err, store.ErrNotFound) {
			return errInvalidKey
		}
		if err != nil {
			return err
		}
		v.CIPlatform = releaseCIPlatform(currentCredential, githubArtifact)
		existing, err := tx.Release(ctx, p.Slug, tag)
		switch {
		case errors.Is(err, store.ErrNotFound):
			created, err := tx.CreateRelease(ctx, v)
			if err != nil {
				return err
			}
			if !created {
				return issue(409, "build_exists", "此构建号已绑定到另一个 Tag。")
			}
		case err != nil:
			return err
		case existing.Withdrawn != nil:
			return withdrawnRelease()
		case existing.Build != v.Build || (existing.Digest != "" && existing.Digest != staged.digest):
			return issue(409, "release_conflict", "此 Tag 已绑定到其他构建号或产物。")
		case existing.Published != nil:
			current, err := tx.Project(ctx, p.Slug)
			if err != nil {
				return err
			}
			if current.ArchivedAt != nil {
				return archivedProject()
			}
			v, status = existing, http.StatusOK
			return tx.MarkCredentialUsed(ctx, currentCredential, time.Now().Unix(), 0)
		default:
			v.Notes, v.Created = existing.Notes, existing.Created
			changed, err := tx.SetDraftArtifact(ctx, v, existing.DraftRevision)
			if err != nil {
				return err
			}
			if !changed {
				return issue(409, "artifact_changed", "草稿产物已变更，请刷新后重试。")
			}
		}
		v, err = a.signRelease(ctx, tx, v, &staged, p)
		if err != nil {
			return err
		}
		if err := tx.MarkCredentialUsed(ctx, currentCredential, *v.Published, 0); err != nil {
			return err
		}
		return tx.AddActivity(ctx, releaseActivity(v, "release_published", currentCredential))
	})
	if errors.Is(err, errInvalidKey) {
		invalidKey(w)
		return
	}
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, status, v)
}

var errInvalidKey = errors.New("upload credential was revoked")

func (a *app) latest(w http.ResponseWriter, r *http.Request) {
	p, credential, _, ok := a.authorizeProject(w, r, "client")
	if !ok {
		return
	}
	ctx := r.Context()
	var v release
	var err error
	if p.ArchivedAt == nil {
		v, err = a.db.LatestAvailable(ctx, p.Slug)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			internal(w, err)
			return
		}
	}
	if r.Method == http.MethodGet {
		if err := a.db.MarkCredentialUsed(ctx, credential, time.Now().Unix(), 60); err != nil {
			log.Printf("Release Dispatcher: could not record client update check: %v", err)
		}
	}
	if p.ArchivedAt != nil || errors.Is(err, store.ErrNotFound) {
		w.WriteHeader(204)
		return
	}
	jsonResponse(w, 200, envelope{v.Manifest, v.Signature})
}

func (a *app) download(w http.ResponseWriter, r *http.Request) {
	p, _, _, ok := a.authorizeProject(w, r, "client")
	if !ok {
		return
	}
	if p.ArchivedAt != nil {
		notFound(w)
		return
	}
	build, err := strconv.Atoi(r.PathValue("build"))
	if err != nil || build < 0 || build > maxAndroidBuild {
		notFound(w)
		return
	}
	v, err := a.db.AvailableArtifact(r.Context(), p.Slug, build)
	if err != nil {
		report(w, err)
		return
	}
	a.serveArtifact(w, r, p, v)
}

func (a *app) serveArtifact(w http.ResponseWriter, r *http.Request, p project, v release) {
	if !digestPattern.MatchString(v.Digest) {
		internal(w, errors.New("invalid stored artifact digest"))
		return
	}
	file, err := os.Open(filepath.Join(a.dir, v.Digest))
	if err != nil {
		internal(w, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != v.Size {
		internal(w, errors.New("artifact storage size mismatch"))
		return
	}
	name := artifactDownloadName(p, v)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	var modified time.Time
	if v.Published != nil {
		modified = time.Unix(*v.Published, 0)
	} else if v.UploadedAt != nil {
		modified = time.Unix(*v.UploadedAt, 0)
	}
	if r.Method == http.MethodHead {
		http.ServeContent(w, r, name, modified, file)
		return
	}
	response := &artifactResponse{ResponseWriter: w}
	http.ServeContent(response, r, name, modified, file)
	if !response.complete() || r.Context().Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if err := a.db.RecordArtifactDownload(ctx, p.Slug, v.Tag, v.Digest, time.Now().Unix()); err != nil {
		log.Printf("Release Dispatcher: could not record artifact download: %v", err)
	}
}

func artifactDownloadName(p project, v release) string {
	target, _ := store.LookupReleaseTarget(p.Target)
	switch target.Platform {
	case "kindle":
		return "kv-app"
	case "android":
		return "update.apk"
	}
	if v.ArtifactName != "" {
		return v.ArtifactName
	}
	if target.Platform == "esp32" {
		return p.Slug + "-" + v.Tag + ".bin"
	}
	return p.Slug + "-" + v.Tag + "-" + p.Target
}

type artifactResponse struct {
	http.ResponseWriter
	status  int
	written int64
	failed  bool
}

func (w *artifactResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *artifactResponse) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.written += int64(n)
	w.failed = w.failed || err != nil
	return n, err
}

func (w *artifactResponse) ReadFrom(r io.Reader) (int64, error) {
	n, err := io.Copy(w.ResponseWriter, r)
	w.written += n
	w.failed = w.failed || err != nil
	return n, err
}

func (w *artifactResponse) complete() bool {
	if w.failed || (w.status != http.StatusOK && w.status != http.StatusPartialContent) {
		return false
	}
	size, err := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64)
	return err == nil && size > 0 && w.written == size
}
