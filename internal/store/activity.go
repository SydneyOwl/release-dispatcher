package store

import (
	"context"

	"gorm.io/gorm/clause"
)

type Activity struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	Project    string `gorm:"not null;index:activity_project,priority:1" json:"project"`
	At         int64  `gorm:"not null;index;index:activity_project,priority:2" json:"at"`
	Action     string `gorm:"not null" json:"action"`
	Source     string `gorm:"not null" json:"source"`
	CIPlatform string `gorm:"not null;default:''" json:"ciPlatform,omitempty"`
	Actor      string `gorm:"not null" json:"actor"`
	ActorID    string `gorm:"not null;default:''" json:"actorId,omitempty"`
	Subject    string `gorm:"not null" json:"subject"`
	SubjectID  string `gorm:"not null;default:''" json:"subjectId,omitempty"`
	Tag        string `gorm:"not null;default:''" json:"tag,omitempty"`
	Result     string `gorm:"not null" json:"result"`
	Code       string `gorm:"not null;default:''" json:"code,omitempty"`
}

type ActivityFilter struct {
	Project, Action string
	From, To        int64
}

func (s *Store) AddActivity(ctx context.Context, event Activity) error {
	if event.Source == "web" {
		var admin Admin
		result := s.db.WithContext(ctx).Select("Username").Limit(1).Find(&admin)
		if result.Error != nil {
			return result.Error
		}
		event.Actor = admin.Username
	}
	return s.db.WithContext(ctx).Create(&event).Error
}

func (s *Store) Activities(ctx context.Context, filter ActivityFilter, offset, limit int) ([]Activity, error) {
	items := make([]Activity, 0, limit)
	query := s.db.WithContext(ctx).Model(&Activity{})
	if filter.Project != "" {
		query = query.Where(map[string]any{"project": filter.Project})
	}
	if filter.Action != "" {
		query = query.Where(map[string]any{"action": filter.Action})
	}
	if filter.From != 0 {
		query = query.Where(clause.Gte{Column: "at", Value: filter.From})
	}
	if filter.To != 0 {
		query = query.Where(clause.Lt{Column: "at", Value: filter.To})
	}
	err := query.Order(clause.OrderBy{Columns: []clause.OrderByColumn{
		{Column: clause.Column{Name: "at"}, Desc: true},
		{Column: clause.Column{Name: "id"}, Desc: true},
	}}).Offset(offset).Limit(limit).Find(&items).Error
	return items, err
}
