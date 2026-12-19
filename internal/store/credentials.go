package store

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Store) credentials(ctx context.Context, project, kind string) *gorm.DB {
	return s.db.WithContext(ctx).Model(&Credential{}).Where(map[string]any{"project": project, "kind": kind})
}

func (s *Store) Credentials(ctx context.Context, project, kind, status string, offset, limit int) ([]Credential, error) {
	items := make([]Credential, 0, limit)
	query := s.credentials(ctx, project, kind).Omit("Digest").Where("hidden_at IS NULL")
	switch status {
	case "active":
		query = query.Where(clause.Eq{Column: "revoked", Value: nil})
	case "revoked":
		query = query.Where(clause.Neq{Column: "revoked", Value: nil})
	}
	err := query.Order(clause.OrderBy{Columns: []clause.OrderByColumn{
		{Column: clause.Column{Name: "created"}, Desc: true}, {Column: clause.Column{Name: "id"}, Desc: true},
	}}).Offset(offset).Limit(limit).Find(&items).Error
	if err != nil || kind != "client" || len(items) == 0 {
		return items, err
	}
	byID := make(map[string]*Credential, len(items))
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
		byID[ids[i]] = &items[i]
	}
	var counts []struct {
		CredentialID string
		Count        int
	}
	err = s.db.WithContext(ctx).Model(&DeviceBackup{}).Select("credential_id, COUNT(*) AS count").
		Where("project = ? AND credential_id IN ?", project, ids).Group("credential_id").Scan(&counts).Error
	for _, row := range counts {
		byID[row.CredentialID].BackupCount = row.Count
	}
	return items, err
}

func (s *Store) CreateCredential(ctx context.Context, value Credential) error {
	return s.db.WithContext(ctx).Create(&value).Error
}

func (s *Store) ActiveClientName(ctx context.Context, project string, names []string) (string, error) {
	var match Credential
	err := s.credentials(ctx, project, "client").Select("name").
		Where("revoked IS NULL AND name IN ?", names).Limit(1).Find(&match).Error
	return match.Name, err
}

func (s *Store) Credential(ctx context.Context, project, kind, id string) (Credential, error) {
	var credential Credential
	err := s.credentials(ctx, project, kind).Omit("Digest").Where(map[string]any{"id": id}).Take(&credential).Error
	return credential, err
}

func (s *Store) ActiveReplacement(ctx context.Context, project, id string) (Credential, error) {
	var credential Credential
	err := s.credentials(ctx, project, "upload").Omit("Digest").Where(map[string]any{"replaces_id": id}).
		Where(clause.Eq{Column: "revoked", Value: nil}).Take(&credential).Error
	return credential, err
}

func (s *Store) UpdateCredentialSettings(ctx context.Context, credential Credential) error {
	return s.credentials(ctx, credential.Project, credential.Kind).Where(map[string]any{"id": credential.ID}).
		Select("Note", "CIPlatform").Updates(credential).Error
}

func (s *Store) RevokeCredential(ctx context.Context, project, kind, id string, now int64) error {
	return s.credentials(ctx, project, kind).Where(map[string]any{"id": id}).
		Where(clause.Eq{Column: "revoked", Value: nil}).Update("revoked", now).Error
}

func (s *Store) HideCredential(ctx context.Context, credential Credential, now int64) error {
	return s.credentials(ctx, credential.Project, credential.Kind).Where(map[string]any{"id": credential.ID}).
		Where("revoked IS NOT NULL AND hidden_at IS NULL").Update("hidden_at", now).Error
}

func (s *Store) ActiveCredential(ctx context.Context, project, kind string, digest []byte) (Credential, error) {
	var credential Credential
	err := s.credentials(ctx, project, kind).Omit("Digest", "Note").Where(clause.Eq{Column: "digest", Value: digest}).
		Where(clause.Eq{Column: "revoked", Value: nil}).Take(&credential).Error
	return credential, err
}

func (s *Store) MarkCredentialUsed(ctx context.Context, v Credential, now, interval int64) error {
	if v.LastUsed != nil && (*v.LastUsed >= now || now-*v.LastUsed < interval) {
		return nil
	}
	return s.credentials(ctx, v.Project, v.Kind).Where(map[string]any{"id": v.ID}).
		Where(clause.Eq{Column: "revoked", Value: nil}).
		Where("last_used IS NULL OR last_used <= ?", now-max(1, interval)).Update("last_used", now).Error
}

func (s *Store) RotationPredecessors(ctx context.Context, project string, ids []string) (map[string]Credential, error) {
	result := make(map[string]Credential)
	if len(ids) == 0 {
		return result, nil
	}
	var credentials []Credential
	err := s.credentials(ctx, project, "upload").Select("ID", "Name", "Revoked").
		Where("id IN ?", ids).Find(&credentials).Error
	for _, item := range credentials {
		result[item.ID] = item
	}
	return result, err
}

func (s *Store) ActiveReplacements(ctx context.Context, project string, ids []string) (map[string]Credential, error) {
	result := make(map[string]Credential)
	if len(ids) == 0 {
		return result, nil
	}
	var credentials []Credential
	err := s.credentials(ctx, project, "upload").Select("Name", "ReplacesID", "LastUsed").
		Where("replaces_id IN ?", ids).Where(clause.Eq{Column: "revoked", Value: nil}).Find(&credentials).Error
	for _, item := range credentials {
		result[item.ReplacesID] = item
	}
	return result, err
}
