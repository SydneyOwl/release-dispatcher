package store

import (
	"context"
	"errors"

	"github.com/SydneyOwl/release-dispatcher/internal/settings"
	"gorm.io/gorm/clause"
)

const globalSettingsID = 1

type GlobalSettings struct {
	ID       int             `gorm:"primaryKey" json:"-"`
	Revision int             `gorm:"not null" json:"revision"`
	Values   settings.Limits `gorm:"embedded" json:"values"`
}

func (s *Store) GlobalSettings(ctx context.Context) (GlobalSettings, error) {
	var config GlobalSettings
	err := s.db.WithContext(ctx).Take(&config, globalSettingsID).Error
	if errors.Is(err, ErrNotFound) {
		return GlobalSettings{ID: globalSettingsID, Values: settings.DefaultLimits()}, nil
	}
	return config, err
}

func (s *Store) SaveGlobalSettings(ctx context.Context, config GlobalSettings) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&config).Error
}
