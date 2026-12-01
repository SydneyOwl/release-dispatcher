package store

import (
	"context"

	"gorm.io/gorm/clause"
)

type GitHubBinding struct {
	Project    string   `gorm:"primaryKey" json:"-"`
	ProjectRef *Project `gorm:"foreignKey:Project;references:Slug" json:"-"`
	Repository string   `gorm:"not null" json:"repository"`
	Workflow   string   `gorm:"not null" json:"workflow"`
	TagPrefix  string   `gorm:"not null" json:"tagPrefix"`
	Token      []byte   `json:"-"`
	Revision   string   `gorm:"not null" json:"-"`
}

type GitHubArtifact struct {
	Repository string `json:"repository"`
	RunID      string `json:"runId"`
	Attempt    int    `json:"attempt"`
	SHA        string `json:"sha"`
}

func (s *Store) GitHubBinding(ctx context.Context, project string) (GitHubBinding, error) {
	var binding GitHubBinding
	err := s.db.WithContext(ctx).Where(map[string]any{"project": project}).Take(&binding).Error
	return binding, err
}

func (s *Store) SaveGitHubBinding(ctx context.Context, binding GitHubBinding, revision string) (bool, error) {
	query := s.db.WithContext(ctx).Model(&GitHubBinding{})
	if revision == "" {
		result := query.Clauses(clause.OnConflict{DoNothing: true}).Create(&binding)
		return result.RowsAffected == 1, result.Error
	}
	result := query.Where(map[string]any{"project": binding.Project, "revision": revision}).
		Select("Repository", "Workflow", "TagPrefix", "Token", "Revision").Updates(binding)
	return result.RowsAffected == 1, result.Error
}

func (s *Store) DeleteGitHubBinding(ctx context.Context, project string) (bool, error) {
	result := s.db.WithContext(ctx).Where(map[string]any{"project": project}).Delete(&GitHubBinding{})
	return result.RowsAffected == 1, result.Error
}
