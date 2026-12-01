package store

import "context"

type ProjectCounts struct {
	Project       string
	Drafts        int
	Available     int
	Withdrawn     int
	LastPublished *int64
}

func (s *Store) ProjectCounts(ctx context.Context, slugs []string) ([]ProjectCounts, error) {
	var rows []ProjectCounts
	err := s.db.WithContext(ctx).Model(&Release{}).Where("project IN ?", slugs).
		Select("project, COUNT(CASE WHEN published IS NULL THEN 1 END) AS drafts, " +
			"COUNT(CASE WHEN published IS NOT NULL AND withdrawn IS NULL THEN 1 END) AS available, " +
			"COUNT(withdrawn) AS withdrawn, MAX(published) AS last_published").
		Group("project").Scan(&rows).Error
	return rows, err
}

// OverviewReleases returns at most two rows per project, regardless of release history size.
func (s *Store) OverviewReleases(ctx context.Context, slugs []string) ([]Release, error) {
	ranked := s.db.WithContext(ctx).Model(&Release{}).
		Select("project, tag, build, created, published, size, artifact_check, "+
			"ROW_NUMBER() OVER (PARTITION BY project, published IS NULL "+
			"ORDER BY CASE WHEN published IS NULL THEN created END DESC, build DESC) AS position").
		Where("project IN ?", slugs).Where("withdrawn IS NULL")
	var rows []Release
	err := s.db.WithContext(ctx).Table("(?) AS ranked", ranked).Where("position = ?", 1).Find(&rows).Error
	return rows, err
}
