package store

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm/clause"
)

func (s *Store) Project(ctx context.Context, slug string) (Project, error) {
	var p Project
	err := s.db.WithContext(ctx).Omit("PrivateKey", "ArtifactScript").Where(map[string]any{"slug": slug}).Take(&p).Error
	return p, err
}

func (s *Store) Projects(ctx context.Context, search, target string, archived bool, offset, limit int) ([]Project, error) {
	items := make([]Project, 0, limit)
	query := s.db.WithContext(ctx).Omit("PrivateKey", "ArtifactScript")
	if archived {
		query = query.Where("archived_at IS NOT NULL")
	} else {
		query = query.Where("archived_at IS NULL")
	}
	if search != "" {
		pattern := searchPattern(search)
		query = query.Where("name LIKE ? ESCAPE '!' OR slug LIKE ? ESCAPE '!'", pattern, pattern)
	}
	if target != "" {
		query = query.Where(map[string]any{"target": target})
	}
	err := query.Order(clause.OrderBy{Columns: []clause.OrderByColumn{
		{Column: clause.Column{Name: "created"}, Desc: true}, {Column: clause.Column{Name: "slug"}},
	}}).Offset(offset).Limit(limit).Find(&items).Error
	return items, err
}

func searchPattern(search string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search) + "%"
}

func (s *Store) CreateProject(ctx context.Context, p Project) (bool, error) {
	if _, ok := LookupReleaseTarget(p.Target); !ok {
		return false, fmt.Errorf("unsupported project target %q", p.Target)
	}
	result := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&p)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) SetProjectArchive(ctx context.Context, slug string, archivedAt *int64) error {
	return s.db.WithContext(ctx).Model(&Project{}).Where("slug = ?", slug).Update("archived_at", archivedAt).Error
}

// DeleteProject removes project-owned rows in the caller's transaction, after it checks publication history.
func (s *Store) DeleteProject(ctx context.Context, slug string) ([]string, error) {
	var digests []string
	if err := s.releases(ctx, slug).Where("digest <> ''").Distinct().Pluck("digest", &digests).Error; err != nil {
		return nil, err
	}
	for _, model := range []any{&ReleaseShare{}, &Release{}, &Credential{}, &SigningKey{}, &GitHubBinding{}} {
		if err := s.db.WithContext(ctx).Where("project = ?", slug).Delete(model).Error; err != nil {
			return nil, err
		}
	}
	return digests, s.db.WithContext(ctx).Where("slug = ?", slug).Delete(&Project{}).Error
}

func (s *Store) ArtifactReferenced(ctx context.Context, digest string) (bool, error) {
	var flag int
	err := s.db.WithContext(ctx).Raw("SELECT EXISTS(SELECT 1 FROM releases WHERE digest = ?)", digest).Scan(&flag).Error
	return flag != 0, err
}

// ReferencedArtifacts lists every artifact digest that a release record still uses.
func (s *Store) ReferencedArtifacts(ctx context.Context) ([]string, error) {
	var digests []string
	err := s.db.WithContext(ctx).Model(&Release{}).Where("digest <> ''").Distinct().Pluck("digest", &digests).Error
	return digests, err
}

func (s *Store) SetArtifactVerification(ctx context.Context, p Project) error {
	return s.db.WithContext(ctx).Model(&Project{}).Where(map[string]any{"slug": p.Slug}).
		Updates(map[string]any{
			"name":                 p.Name,
			"skip_artifact_checks": p.SkipArtifactChecks,
			"apk_package":          p.APKPackage, "apk_certificate": p.APKCertificate,
		}).Error
}

func (s *Store) ArtifactScript(ctx context.Context, slug, digest string) (string, error) {
	var p Project
	err := s.db.WithContext(ctx).Select("ArtifactScript").
		Where(map[string]any{"slug": slug, "artifact_script_sha": digest}).Take(&p).Error
	return p.ArtifactScript, err
}

func (s *Store) UpdateArtifactScript(ctx context.Context, slug, expected, source, digest string) (bool, error) {
	result := s.db.WithContext(ctx).Model(&Project{}).
		Where(map[string]any{"slug": slug, "artifact_script_sha": expected}).
		Updates(map[string]any{"artifact_script": source, "artifact_script_sha": digest})
	return result.RowsAffected == 1, result.Error
}

func (s *Store) SetSigning(ctx context.Context, slug string, private, public []byte) (bool, error) {
	result := s.db.WithContext(ctx).Model(&Project{}).Where(map[string]any{"slug": slug}).Where(clause.Eq{Column: "public_key", Value: nil}).
		Updates(map[string]any{"private_key": private, "public_key": public, "signing_revoked_at": nil})
	return result.RowsAffected == 1, result.Error
}

// RevokeSigning runs in the same transaction as retiring the project's releases.
func (s *Store) RevokeSigning(ctx context.Context, slug string, now int64) error {
	return s.db.WithContext(ctx).Model(&Project{}).Where(map[string]any{"slug": slug}).
		Updates(map[string]any{"private_key": nil, "public_key": nil, "signing_revoked_at": now}).Error
}

func (s *Store) PrivateKey(ctx context.Context, slug string) ([]byte, error) {
	var p Project
	err := s.db.WithContext(ctx).Select("PrivateKey").Where(map[string]any{"slug": slug}).Take(&p).Error
	return p.PrivateKey, err
}
