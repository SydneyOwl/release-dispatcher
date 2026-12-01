package store

import (
	"context"

	"gorm.io/gorm/clause"
)

type SigningKey struct {
	Project     string `gorm:"primaryKey" json:"-"`
	Fingerprint string `gorm:"primaryKey" json:"fingerprint"`
	Created     *int64 `json:"created"`
	Revoked     *int64 `json:"revoked"`
}

func (s *Store) SaveSigningKey(ctx context.Context, key SigningKey) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "project"}, {Name: "fingerprint"}},
		DoUpdates: clause.AssignmentColumns([]string{"revoked"}),
	}).Create(&key).Error
}

func (s *Store) SigningKey(ctx context.Context, project, fingerprint string) (SigningKey, error) {
	var key SigningKey
	err := s.db.WithContext(ctx).Where(map[string]any{"project": project, "fingerprint": fingerprint}).Take(&key).Error
	return key, err
}

func (s *Store) RevokedSigningKeys(ctx context.Context, project string, offset, limit int) ([]SigningKey, error) {
	items := make([]SigningKey, 0, limit)
	err := s.db.WithContext(ctx).Where(map[string]any{"project": project}).Where(clause.Neq{Column: "revoked", Value: nil}).
		Order(clause.OrderBy{Columns: []clause.OrderByColumn{
			{Column: clause.Column{Name: "revoked"}, Desc: true}, {Column: clause.Column{Name: "fingerprint"}},
		}}).Offset(offset).Limit(limit).Find(&items).Error
	return items, err
}

type SigningImpact struct {
	Count   int64
	Highest int
}

func (s *Store) SigningImpact(ctx context.Context, project string) (SigningImpact, error) {
	var value SigningImpact
	err := s.published(ctx, project).Where(clause.Eq{Column: "withdrawn", Value: nil}).
		Select("COUNT(*) AS count, COALESCE(MAX(build), -1) AS highest").Scan(&value).Error
	return value, err
}
