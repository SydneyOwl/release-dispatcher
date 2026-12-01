package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const sharePath = "/share/"

var extractionCodePattern = regexp.MustCompile(`^[A-Za-z0-9]{6,32}$`)

//go:embed share_page.html
var shareHTML string

//go:embed share_page.css
var shareCSS string

var shareTemplate = template.Must(template.New("share").Parse(shareHTML))

func (a *app) shareMAC(purpose, value string) []byte {
	mac := hmac.New(sha256.New, a.master)
	mac.Write([]byte(purpose + "\x00" + value))
	return mac.Sum(nil)
}

func (a *app) shareToken(id string) string {
	return id + "." + base64.RawURLEncoding.EncodeToString(a.shareMAC("release-share-token", id))
}

func (a *app) shareCodeDigest(id, code string) []byte {
	return a.shareMAC("release-share-code", id+"\x00"+code)
}

type shareRow struct {
	store.ReleaseShare
	Protected bool   `json:"protected"`
	Status    string `json:"status"`
	URL       string `json:"url,omitempty"`
}

func shareable(v release) bool {
	return v.Published != nil && v.Withdrawn == nil && v.Size > 0
}

func (a *app) describeShare(s store.ReleaseShare, v release, now int64, archived bool) shareRow {
	row := shareRow{ReleaseShare: s, Protected: len(s.CodeDigest) != 0}
	switch {
	case s.Revoked != nil:
		row.Status = "revoked"
	case s.Expires != nil && *s.Expires <= now:
		row.Status = "expired"
	case archived || !shareable(v):
		row.Status = "unavailable"
	default:
		row.Status = "active"
		row.URL = a.origin + sharePath + a.shareToken(s.ID)
	}
	return row
}

func (a *app) listReleaseShares(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tag := r.PathValue("tag")
	v, err := a.db.Release(ctx, p.Slug, tag)
	if err != nil {
		report(w, err)
		return
	}
	offset := pageOffset(r)
	shares, err := a.db.ReleaseShares(ctx, p.Slug, tag, offset, 51)
	if err != nil {
		report(w, err)
		return
	}
	now := time.Now().Unix()
	items := make([]shareRow, len(shares))
	for i, s := range shares {
		items[i] = a.describeShare(s, v, now, p.ArchivedAt != nil)
	}
	writePage(w, items, offset)
}

func (a *app) createReleaseShare(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Expires *int64 `json:"expires"`
		Code    string `json:"code"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	code := strings.TrimSpace(input.Code)
	if code != "" && !extractionCodePattern.MatchString(code) {
		problem(w, 400, "invalid_share_code", "提取码须为 6–32 位英文字母或数字。")
		return
	}
	ctx := r.Context()
	now := time.Now().Unix()
	if input.Expires != nil && (*input.Expires <= now || *input.Expires > 253402300799) {
		problem(w, 400, "invalid_share_expiry", "请选择将来的到期时间。")
		return
	}
	s := store.ReleaseShare{
		ID: newToken(), Project: r.PathValue("project"), Tag: r.PathValue("tag"), Created: now, Expires: input.Expires,
	}
	if code != "" {
		s.CodeDigest = a.shareCodeDigest(s.ID, code)
	}
	var v release
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		p, err := tx.Project(ctx, s.Project)
		if err != nil {
			return err
		}
		if p.ArchivedAt != nil {
			return archivedProject()
		}
		v, err = tx.Release(ctx, s.Project, s.Tag)
		if err != nil {
			return err
		}
		if !shareable(v) {
			return issue(409, "release_not_shareable", "只有在架且有产物的版本可以创建分享。")
		}
		if err := tx.CreateReleaseShare(ctx, s); err != nil {
			return err
		}
		return tx.AddActivity(ctx, shareActivity(s, "share_created"))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 201, a.describeShare(s, v, now, false))
}

func (a *app) revokeReleaseShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, project, tag := r.PathValue("id"), r.PathValue("project"), r.PathValue("tag")
	if !tokenPattern.MatchString(id) {
		notFound(w)
		return
	}
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		s, err := tx.ReleaseShare(ctx, id)
		if err != nil {
			return err
		}
		if s.Project != project || s.Tag != tag {
			return store.ErrNotFound
		}
		changed, err := tx.RevokeReleaseShare(ctx, project, tag, id, time.Now().Unix())
		if err != nil || !changed {
			return err
		}
		return tx.AddActivity(ctx, shareActivity(s, "share_revoked"))
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func shareActivity(s store.ReleaseShare, action string) store.Activity {
	event := webActivity(s.Project, action, s.Tag)
	event.Tag = s.Tag
	return event
}

type sharedRelease struct {
	Project, Tag, Size, Digest, Expiry, DownloadURL string
	Build                                           int
	Protected                                       bool
}

func (a *app) publicShare(r *http.Request) (store.ReleaseShare, project, release, error) {
	ctx := r.Context()
	token := r.PathValue("token")
	id, proof, ok := strings.Cut(token, ".")
	if !ok || !tokenPattern.MatchString(id) || !tokenPattern.MatchString(proof) ||
		!hmac.Equal([]byte(token), []byte(a.shareToken(id))) {
		return store.ReleaseShare{}, project{}, release{}, store.ErrNotFound
	}
	s, err := a.db.ReleaseShare(ctx, id)
	if err != nil {
		return s, project{}, release{}, err
	}
	if s.Revoked != nil || (s.Expires != nil && *s.Expires <= time.Now().Unix()) {
		return s, project{}, release{}, store.ErrNotFound
	}
	v, err := a.db.Release(ctx, s.Project, s.Tag)
	if err != nil {
		return s, project{}, v, err
	}
	if !shareable(v) {
		return s, project{}, v, store.ErrNotFound
	}
	p, err := a.db.Project(ctx, s.Project)
	if err == nil && p.ArchivedAt != nil {
		return s, p, v, store.ErrNotFound
	}
	return s, p, v, err
}

func (a *app) sharePage(w http.ResponseWriter, r *http.Request) {
	s, p, v, err := a.publicShare(r)
	if err != nil {
		shareError(w, r, err)
		return
	}
	renderShare(w, r, http.StatusOK, sharePageData(r, s, p, v), "")
}

func (a *app) shareDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	s, p, v, err := a.publicShare(r)
	if err != nil {
		shareError(w, r, err)
		return
	}
	if len(s.CodeDigest) != 0 {
		data := sharePageData(r, s, p, v)
		if r.Method != http.MethodPost {
			renderShare(w, r, http.StatusForbidden, data, shareCodeRequired)
			return
		}
		ip := a.requestIP(r)
		if !a.shareLimit.allowed(ip) {
			w.Header().Set("Retry-After", "180")
			renderShare(w, r, http.StatusTooManyRequests, data, shareRateLimited)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := r.ParseForm(); err != nil {
			a.shareLimit.failed(ip)
			renderShare(w, r, http.StatusBadRequest, data, shareCodeUnreadable)
			return
		}
		code := strings.TrimSpace(r.PostForm.Get("code"))
		if !extractionCodePattern.MatchString(code) || !hmac.Equal(s.CodeDigest, a.shareCodeDigest(s.ID, code)) {
			a.shareLimit.failed(ip)
			renderShare(w, r, http.StatusForbidden, data, shareCodeInvalid)
			return
		}
	}
	a.serveArtifact(w, r, p, v)
}

func sharePageData(r *http.Request, s store.ReleaseShare, p project, v release) *sharedRelease {
	data := &sharedRelease{
		Project: p.Name, Tag: v.Tag, Build: v.Build, Size: fmt.Sprintf("%.1f MiB", float64(v.Size)/(1<<20)),
		Digest: v.Digest, DownloadURL: sharePath + r.PathValue("token") + "/download", Protected: len(s.CodeDigest) != 0,
	}
	if s.Expires != nil {
		data.Expiry = time.Unix(*s.Expires, 0).UTC().Format("2006-01-02 15:04 UTC")
	}
	return data
}

func shareError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		renderShare(w, r, http.StatusNotFound, nil, shareUnavailable)
		return
	}
	internal(w, err)
}

func renderShare(w http.ResponseWriter, r *http.Request, status int, release *sharedRelease, message shareMessage) {
	locale := shareLocale(r)
	text := shareTextByLocale[locale]
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", locale)
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(status)
	_ = shareTemplate.Execute(w, struct {
		Locale  string
		Text    shareText
		Release *sharedRelease
		Message string
	}{locale, text, release, text.Messages[message]})
}

func shareStylesheet(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write([]byte(shareCSS))
}
