package httpapi

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,34}[a-z0-9])?$`)
var apkPackagePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type project = store.Project

type projectResponse struct {
	project
	Signing         bool `json:"signing"`
	VerifyArtifacts bool `json:"verifyArtifacts"`
}

func describeProject(p project) projectResponse {
	return projectResponse{p, len(p.PublicKey) != 0, builtinAvailable(p) && !p.SkipArtifactChecks}
}

func (a *app) project(w http.ResponseWriter, r *http.Request) (project, bool) {
	p, err := a.db.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		report(w, err)
	}
	return p, err == nil
}

func pageOffset(r *http.Request) int {
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || offset < 0 || offset > 1_000_000 {
		return 0
	}
	return offset
}

type page[T any] struct {
	Items []T  `json:"items"`
	Next  *int `json:"next"`
}

func newPage[T any](items []T, offset int) page[T] {
	var next *int
	if len(items) > 50 {
		cursor := offset + 50
		next = &cursor
		items = items[:50]
	}
	return page[T]{items, next}
}

func writePage[T any](w http.ResponseWriter, items []T, offset int) {
	jsonResponse(w, 200, newPage(items, offset))
}

type projectVerificationInput struct {
	VerifyArtifacts *bool  `json:"verifyArtifacts"`
	APKPackage      string `json:"apkPackage"`
	APKCertificate  string `json:"apkCertificate"`
}

func (input projectVerificationInput) apply(p *project) error {
	p.SkipArtifactChecks = input.VerifyArtifacts == nil || !*input.VerifyArtifacts
	if !builtinAvailable(*p) {
		if !p.SkipArtifactChecks {
			return issue(400, "builtin_check_unavailable", "此平台可以使用自定义脚本校验产物。")
		}
		return nil
	}
	target, _ := store.LookupReleaseTarget(p.Target)
	if target.Platform != "android" {
		return nil
	}
	if input.APKPackage != "" || input.APKCertificate != "" {
		p.APKPackage = strings.TrimSpace(input.APKPackage)
		p.APKCertificate = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(input.APKCertificate), ":", ""))
	}
	if p.SkipArtifactChecks && p.APKPackage == "" && p.APKCertificate == "" {
		return nil
	}
	return requireAPKIdentity(*p)
}

func requireAPKIdentity(p project) error {
	if len(p.APKPackage) > 255 || !apkPackagePattern.MatchString(p.APKPackage) || !digestPattern.MatchString(p.APKCertificate) {
		return issue(400, "invalid_apk_identity", "校验 Android 产物前，请在项目设置填写包名和签名证书 SHA-256。")
	}
	return nil
}

func (a *app) createProject(w http.ResponseWriter, r *http.Request) {
	limits, ok := a.requestLimits(w, r)
	if !ok {
		return
	}
	var input struct {
		Slug, Name, Target string
		ArtifactScript     string `json:"artifactScript"`
		projectVerificationInput
	}
	if !decodeJSONLimit(w, r, &input, 6*limits.ScriptSourceBytes()+8192) {
		return
	}
	p := project{Slug: input.Slug, Name: strings.TrimSpace(input.Name), Target: input.Target, Created: time.Now().Unix()}
	p.Backups = store.DefaultBackupSettings()
	_, validTarget := store.LookupReleaseTarget(p.Target)
	if !slugPattern.MatchString(p.Slug) || !validName(p.Name) || !validTarget {
		problem(w, 400, "invalid_project", "请检查项目名称、标识和更新目标。")
		return
	}
	if err := input.apply(&p); err != nil {
		report(w, err)
		return
	}
	p.ArtifactScript = input.ArtifactScript
	p.ArtifactScriptSHA, ok = a.checkArtifactScript(w, r, limits, p.ArtifactScript, "")
	if !ok {
		return
	}
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		created, err := tx.CreateProject(ctx, p)
		if err != nil {
			return err
		}
		if !created {
			return issue(409, "project_exists", "此项目标识已存在。")
		}
		if err := tx.AddActivity(ctx, webActivity(p.Slug, "project_created", p.Slug)); err != nil || p.ArtifactScriptSHA == "" {
			return err
		}
		return tx.AddActivity(ctx, webActivity(p.Slug, "artifact_script_updated", p.Slug))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 201, describeProject(p))
}

func (a *app) setProjectVerification(w http.ResponseWriter, r *http.Request) {
	limits, ok := a.requestLimits(w, r)
	if !ok {
		return
	}
	var input struct {
		Name           *string               `json:"name"`
		ArtifactScript *artifactScriptChange `json:"artifactScript"`
		projectVerificationInput
	}
	if !decodeJSONLimit(w, r, &input, 6*limits.ScriptSourceBytes()+8192) {
		return
	}
	if input.VerifyArtifacts == nil {
		problem(w, 400, "verification_setting_required", "请选择是否开启产物校验。")
		return
	}
	var scriptDigest string
	if script := input.ArtifactScript; script != nil {
		if !script.valid(w) {
			return
		}
		scriptDigest, ok = a.checkArtifactScript(w, r, limits, *script.Source, *script.ExpectedSHA256)
		if !ok {
			return
		}
	}
	ctx := r.Context()
	var p project
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		var err error
		p, err = tx.Project(ctx, r.PathValue("project"))
		if err != nil {
			return err
		}
		previous := p
		if input.Name != nil {
			p.Name = strings.TrimSpace(*input.Name)
			if !validName(p.Name) {
				return issue(400, "invalid_name", "项目名称应为 1–80 个字符。")
			}
		}
		if err := input.apply(&p); err != nil {
			return err
		}
		if script := input.ArtifactScript; script != nil {
			if *script.ExpectedSHA256 != p.ArtifactScriptSHA {
				return artifactScriptChanged()
			}
			if err := saveArtifactScript(ctx, tx, &p, *script.Source, scriptDigest); err != nil {
				return err
			}
		}
		if p.Name == previous.Name && p.SkipArtifactChecks == previous.SkipArtifactChecks &&
			p.APKPackage == previous.APKPackage && p.APKCertificate == previous.APKCertificate {
			return nil
		}
		if err := tx.SetArtifactVerification(ctx, p); err != nil {
			return err
		}
		return tx.AddActivity(ctx, webActivity(p.Slug, "settings_changed", p.Slug))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, describeProject(p))
}

func validName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n > 0 && n <= 80 && !strings.ContainsAny(name, "\r\n\x00")
}

func invalidKey(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	problem(w, 401, "invalid_key", "凭据无效、已撤销或与项目不匹配。")
}
