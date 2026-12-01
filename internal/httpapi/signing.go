package httpapi

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func (a *app) createSigning(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		internal(w, err)
		return
	}
	sealed, err := a.seal(private.Seed(), "project-"+p.Slug)
	if err != nil {
		internal(w, err)
		return
	}
	ctx := r.Context()
	now := time.Now().Unix()
	record := store.SigningKey{Project: p.Slug, Fingerprint: signingFingerprint(public), Created: &now}
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		changed, err := tx.SetSigning(ctx, p.Slug, sealed, public)
		if err != nil {
			return err
		}
		if !changed {
			return issue(409, "key_exists", "项目已有签名密钥。")
		}
		if err := tx.SaveSigningKey(ctx, record); err != nil {
			return err
		}
		return tx.AddActivity(ctx, webActivity(p.Slug, "signing_created", record.Fingerprint))
	})
	if err != nil {
		report(w, err)
		return
	}
	signingResponse(w, 201, public, record)
}

func (a *app) getSigning(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	if len(p.PublicKey) == 0 {
		notFound(w)
		return
	}
	fingerprint := signingFingerprint(p.PublicKey)
	record, err := a.db.SigningKey(r.Context(), p.Slug, fingerprint)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		internal(w, err)
		return
	}
	record.Fingerprint = fingerprint
	signingResponse(w, 200, ed25519.PublicKey(p.PublicKey), record)
}

func (a *app) revokeSigning(w http.ResponseWriter, r *http.Request) {
	var input struct {
		PublicKey      []byte `json:"publicKey"`
		ConfirmProject string `json:"confirmProject"`
		Impact         string `json:"impact"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if len(input.PublicKey) != ed25519.PublicKeySize {
		problem(w, 400, "invalid_public_key", "请选择要撤销的项目公钥。")
		return
	}
	if input.ConfirmProject != r.PathValue("project") {
		problem(w, 400, "confirmation_required", "请输入此项目的标识以确认撤销。")
		return
	}
	ctx := r.Context()
	var p project
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		var err error
		p, err = tx.Project(ctx, r.PathValue("project"))
		if err != nil || len(p.PublicKey) == 0 {
			return err
		}
		if !bytes.Equal(input.PublicKey, p.PublicKey) {
			return signingChanged()
		}
		impact, err := tx.SigningImpact(ctx, p.Slug)
		if err != nil {
			return err
		}
		if input.Impact != impactVersion(impact) {
			return issue(409, "signing_impact_changed", "受影响版本已变更，请重新查看预览。")
		}
		now := time.Now().Unix()
		fingerprint := signingFingerprint(p.PublicKey)
		if err := tx.RevokeSigning(ctx, p.Slug, now); err != nil {
			return err
		}
		if err := tx.RetireSigningReleases(ctx, p.Slug, now); err != nil {
			return err
		}
		if err := tx.SaveSigningKey(ctx, store.SigningKey{Project: p.Slug, Fingerprint: fingerprint, Revoked: &now}); err != nil {
			return err
		}
		p.PublicKey, p.SigningRevokedAt = nil, &now
		return tx.AddActivity(ctx, webActivity(p.Slug, "signing_revoked", fingerprint))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, describeProject(p))
}

func signingChanged() error {
	return issue(409, "signing_changed", "项目签名密钥已变更，请刷新后重试。")
}

func signingResponse(w http.ResponseWriter, status int, public ed25519.PublicKey, record store.SigningKey) {
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		internal(w, err)
		return
	}
	jsonResponse(w, status, struct {
		store.SigningKey
		Algorithm string `json:"algorithm"`
		PEM       string `json:"pem"`
		Raw       string `json:"raw"`
	}{record, "Ed25519", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), base64.StdEncoding.EncodeToString(public)})
}

func signingFingerprint(public []byte) string {
	digest := sha256.Sum256(public)
	return hex.EncodeToString(digest[:])
}

func (a *app) signingHistory(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	offset := pageOffset(r)
	items, err := a.db.RevokedSigningKeys(r.Context(), p.Slug, offset, 51)
	if err != nil {
		internal(w, err)
		return
	}
	writePage(w, items, offset)
}

// New releases always increase the highest published build. The highest available
// build and the count therefore change whenever the set of available releases changes.
func impactVersion(impact store.SigningImpact) string {
	return fmt.Sprintf("%d:%d", impact.Count, impact.Highest)
}

func (a *app) signingImpact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	offset := pageOffset(r)
	var impact store.SigningImpact
	var rows []release
	var fingerprint string
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		p, err := tx.Project(ctx, r.PathValue("project"))
		if err != nil {
			return err
		}
		if len(p.PublicKey) == 0 {
			return signingChanged()
		}
		fingerprint = signingFingerprint(p.PublicKey)
		impact, err = tx.SigningImpact(ctx, p.Slug)
		if err != nil {
			return err
		}
		rows, err = tx.Releases(ctx, p.Slug, store.ReleaseFilter{Status: "available"}, offset, 51)
		return err
	})
	if err != nil {
		report(w, err)
		return
	}
	var next *int
	if len(rows) > 50 {
		value := offset + 50
		next = &value
		rows = rows[:50]
	}
	items := make([]*releaseReference, 0, len(rows))
	for _, v := range rows {
		items = append(items, reference(v))
	}
	jsonResponse(w, 200, struct {
		Count       int64               `json:"count"`
		Version     string              `json:"version"`
		Fingerprint string              `json:"fingerprint"`
		Items       []*releaseReference `json:"items"`
		Next        *int                `json:"next"`
	}{impact.Count, impactVersion(impact), fingerprint, items, next})
}
