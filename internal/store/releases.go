package store

import (
	"context"
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Store) releases(ctx context.Context, project string) *gorm.DB {
	return s.db.WithContext(ctx).Model(&Release{}).Where(map[string]any{"project": project})
}

type ReleaseFilter struct{ Search, Status, Source, Sort string }

func (s *Store) Releases(ctx context.Context, project string, filter ReleaseFilter, offset, limit int) ([]Release, error) {
	items := make([]Release, 0, limit)
	query := s.releases(ctx, project).Omit("Manifest", "Signature")
	if filter.Search != "" {
		pattern := searchPattern(filter.Search)
		if build, err := strconv.Atoi(filter.Search); err == nil {
			query = query.Where("tag LIKE ? ESCAPE '!' OR build = ?", pattern, build)
		} else {
			query = query.Where("tag LIKE ? ESCAPE '!'", pattern)
		}
	}
	switch filter.Status {
	case "draft":
		query = query.Where(clause.Eq{Column: "published", Value: nil})
	case "available":
		query = query.Where(clause.Neq{Column: "published", Value: nil}).Where(clause.Eq{Column: "withdrawn", Value: nil})
	case "withdrawn":
		query = query.Where(clause.Neq{Column: "withdrawn", Value: nil})
	}
	if filter.Source != "" {
		query = query.Where(map[string]any{"source": filter.Source})
	}
	if filter.Sort == "created" {
		query = query.Order(clause.OrderByColumn{Column: clause.Column{Name: "created"}, Desc: true})
	}
	err := query.Order(clause.OrderByColumn{Column: clause.Column{Name: "build"}, Desc: filter.Sort != "build-asc"}).Offset(offset).Limit(limit).Find(&items).Error
	return items, err
}

func (s *Store) Release(ctx context.Context, project, tag string) (Release, error) {
	var v Release
	err := s.releases(ctx, project).Omit("Manifest", "Signature").Where(map[string]any{"tag": tag}).Take(&v).Error
	return v, err
}

func (s *Store) PreviousArtifactRelease(ctx context.Context, project string, build int) (Release, error) {
	var v Release
	err := s.published(ctx, project).Select("Tag", "Build", "ArtifactName", "Digest", "Size").
		Where("build < ? AND size > 0", build).Order("build DESC").Take(&v).Error
	return v, err
}

func (s *Store) ArtifactBaselineTags(ctx context.Context, project, currentTag string) ([]string, error) {
	var tags []string
	err := s.releases(ctx, project).Where("tag <> ? AND size > 0 AND digest <> ''", currentTag).
		Order("build DESC").Pluck("tag", &tags).Error
	return tags, err
}

func (s *Store) ReleasesForGitHubRuns(ctx context.Context, project, repo string, runIDs []string) ([]Release, error) {
	var items []Release
	err := s.releases(ctx, project).Select("GitHubArtifact").
		Where("json_extract(git_hub_artifact, '$.repository') = ? AND json_extract(git_hub_artifact, '$.runId') IN ?", repo, runIDs).
		Find(&items).Error
	return items, err
}

func (s *Store) CreateRelease(ctx context.Context, v Release) (bool, error) {
	result := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&v)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) draft(ctx context.Context, v Release, revision string) *gorm.DB {
	return s.releases(ctx, v.Project).Where(map[string]any{"tag": v.Tag, "draft_revision": revision}).
		Where(clause.Eq{Column: "published", Value: nil})
}

func (s *Store) SetDraftArtifact(ctx context.Context, v Release, revision string) (bool, error) {
	result := s.draft(ctx, v, revision).Select("Digest", "MD5", "Size", "Source", "ArtifactCheck",
		"ArtifactName", "UploadedAt", "DraftRevision", "GitHubArtifact", "CIPlatform").Updates(v)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) SetArtifactCheck(ctx context.Context, v Release) error {
	return s.releases(ctx, v.Project).Where(map[string]any{"tag": v.Tag}).
		Updates(map[string]any{"artifact_check": v.ArtifactCheck, "md5": v.MD5}).Error
}

func (s *Store) EditDraft(ctx context.Context, v Release, revision string) error {
	return s.draft(ctx, v, revision).Updates(map[string]any{"notes": v.Notes, "draft_revision": v.DraftRevision}).Error
}

func (s *Store) DeleteDraft(ctx context.Context, v Release) error {
	return s.draft(ctx, v, v.DraftRevision).Delete(&Release{}).Error
}

func (s *Store) Publish(ctx context.Context, v Release) error {
	return s.releases(ctx, v.Project).Where(map[string]any{"tag": v.Tag}).
		Updates(map[string]any{"manifest": v.Manifest, "signature": v.Signature, "published": v.Published,
			"signing_fingerprint": v.SigningFingerprint, "draft_revision": ""}).Error
}

func (s *Store) published(ctx context.Context, project string) *gorm.DB {
	return s.releases(ctx, project).Where(clause.Neq{Column: "published", Value: nil})
}

func (s *Store) HighestPublishedBuild(ctx context.Context, project string) (int, error) {
	var v Release
	result := s.published(ctx, project).Select("Build").Order(clause.OrderByColumn{Column: clause.Column{Name: "build"}, Desc: true}).Limit(1).Find(&v)
	if result.RowsAffected == 0 {
		return -1, result.Error
	}
	return v.Build, result.Error
}

func (s *Store) Withdraw(ctx context.Context, v Release) error {
	return s.published(ctx, v.Project).Where(map[string]any{"tag": v.Tag}).Where(clause.Eq{Column: "withdrawn", Value: nil}).
		Updates(map[string]any{"withdrawn": v.Withdrawn, "withdrawal_reason": v.WithdrawalReason}).Error
}

func (s *Store) RetireSigningReleases(ctx context.Context, project string, now int64) error {
	if err := s.published(ctx, project).Where(clause.Eq{Column: "withdrawn", Value: nil}).
		Updates(map[string]any{"withdrawn": now, "withdrawal_reason": "项目签名密钥已撤销"}).Error; err != nil {
		return err
	}
	return s.releases(ctx, project).Where(clause.Eq{Column: "published", Value: nil}).Update("artifact_check", "").Error
}

func (s *Store) LatestAvailable(ctx context.Context, project string) (Release, error) {
	return s.latestAvailable(ctx, project, "", "Manifest", "Signature")
}

func (s *Store) LatestAvailableArtifact(ctx context.Context, project string) (Release, error) {
	return s.latestAvailable(ctx, project, "", "Tag", "Build", "Digest", "MD5", "Size", "Published", "ArtifactName")
}

func (s *Store) NextAvailable(ctx context.Context, project, excludeTag string) (Release, error) {
	return s.latestAvailable(ctx, project, excludeTag, "Tag", "Build", "Published")
}

func (s *Store) latestAvailable(ctx context.Context, project, excludeTag string, fields ...string) (Release, error) {
	var v Release
	query := s.published(ctx, project).Where(clause.Eq{Column: "withdrawn", Value: nil})
	if excludeTag != "" {
		query = query.Where(clause.Neq{Column: "tag", Value: excludeTag})
	}
	err := query.Select(fields).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "build"}, Desc: true}).Take(&v).Error
	return v, err
}

func (s *Store) AvailableArtifact(ctx context.Context, project string, build int) (Release, error) {
	var v Release
	err := s.published(ctx, project).Where(clause.Eq{Column: "withdrawn", Value: nil}).Where(clause.Eq{Column: "build", Value: build}).
		Select("Tag", "Digest", "Size", "Published", "ArtifactName").Take(&v).Error
	return v, err
}

func (s *Store) RecordArtifactDownload(ctx context.Context, project, tag, digest string, now int64) error {
	return s.releases(ctx, project).Where(map[string]any{"tag": tag, "digest": digest}).
		Where(clause.Or(
			clause.Eq{Column: "last_downloaded_at", Value: nil},
			clause.Lt{Column: "last_downloaded_at", Value: now},
		)).Update("last_downloaded_at", now).Error
}
