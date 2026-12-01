package store

import (
	"context"

	"gorm.io/gorm/clause"
)

func (s *Store) ReleaseShares(ctx context.Context, project, tag string, offset, limit int) ([]ReleaseShare, error) {
	items := make([]ReleaseShare, 0, limit)
	err := s.db.WithContext(ctx).Where(map[string]any{"project": project, "tag": tag}).
		Order("created DESC, id DESC").Offset(offset).Limit(limit).Find(&items).Error
	return items, err
}

func (s *Store) ReleaseShare(ctx context.Context, id string) (ReleaseShare, error) {
	var share ReleaseShare
	err := s.db.WithContext(ctx).Where(map[string]any{"id": id}).Take(&share).Error
	return share, err
}

func (s *Store) CreateReleaseShare(ctx context.Context, share ReleaseShare) error {
	return s.db.WithContext(ctx).Create(&share).Error
}

func (s *Store) RevokeReleaseShare(ctx context.Context, project, tag, id string, now int64) (bool, error) {
	result := s.db.WithContext(ctx).Model(&ReleaseShare{}).
		Where(map[string]any{"id": id, "project": project, "tag": tag}).
		Where(clause.Eq{Column: "revoked", Value: nil}).Update("revoked", now)
	return result.RowsAffected == 1, result.Error
}
