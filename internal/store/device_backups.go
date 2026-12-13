package store

import (
	"context"

	"gorm.io/gorm"
)

type BackupSettings struct {
	Enabled   bool `gorm:"not null;default:false" json:"enabled"`
	LimitMiB  int  `gorm:"column:limit_mib;not null;default:1" json:"limitMiB"`
	Keep      int  `gorm:"not null;default:10" json:"keep"`
	Dedupe    bool `gorm:"not null;default:true" json:"dedupe"`
	AutoClean bool `gorm:"not null;default:true" json:"autoClean"`
}

func DefaultBackupSettings() BackupSettings {
	return BackupSettings{LimitMiB: 1, Keep: 10, Dedupe: true, AutoClean: true}
}

func (s *Store) SetBackupSettings(ctx context.Context, project string, v BackupSettings) error {
	return s.db.WithContext(ctx).Model(&Project{}).Where("slug = ?", project).Updates(map[string]any{
		"backup_enabled": v.Enabled, "backup_limit_mib": v.LimitMiB, "backup_keep": v.Keep,
		"backup_dedupe": v.Dedupe, "backup_auto_clean": v.AutoClean,
	}).Error
}

type BackupMetadata struct {
	ID              string `gorm:"not null;unique" json:"id"`
	Created         int64  `gorm:"not null" json:"created"`
	Size            int64  `gorm:"not null" json:"size"`
	SHA256          string `gorm:"not null" json:"sha256"`
	Filename        string `gorm:"not null" json:"filename"`
	ContentType     string `gorm:"not null" json:"contentType"`
	SoftwareVersion string `gorm:"not null" json:"softwareVersion"`
	ConfigVersion   string `gorm:"not null" json:"configVersion"`
	Note            string `gorm:"not null" json:"note"`
}

// Sequence orders commits even when multiple uploads land in the same second.
// Only the random ID is exposed to clients. The encrypted file stays out of list queries.
type DeviceBackup struct {
	Sequence      int64       `gorm:"primaryKey;autoIncrement;index:backups_device,priority:3,sort:desc" json:"-"`
	Project       string      `gorm:"not null;index:backups_device,priority:1" json:"-"`
	CredentialID  string      `gorm:"not null;index:backups_device,priority:2" json:"-"`
	CredentialRef *Credential `gorm:"foreignKey:CredentialID;references:ID" json:"-"`
	BackupMetadata
	Sealed []byte `gorm:"not null" json:"-"`
}

func (s *Store) deviceBackups(ctx context.Context, project, credential string) *gorm.DB {
	return s.db.WithContext(ctx).Model(&DeviceBackup{}).Where("project = ? AND credential_id = ?", project, credential)
}

func (s *Store) HasDeviceBackups(ctx context.Context, project string) (bool, error) {
	var found bool
	err := s.db.WithContext(ctx).Raw("SELECT EXISTS(SELECT 1 FROM device_backups WHERE project = ?)", project).Scan(&found).Error
	return found, err
}

func (s *Store) BackupHistory(ctx context.Context, project, credential string) ([]BackupMetadata, error) {
	items := make([]BackupMetadata, 0)
	err := s.deviceBackups(ctx, project, credential).Order("sequence DESC").Find(&items).Error
	return items, err
}

func (s *Store) DeviceBackup(ctx context.Context, project, credential, id string) (DeviceBackup, error) {
	var item DeviceBackup
	query := s.deviceBackups(ctx, project, credential)
	if id == "latest" {
		query = query.Order("sequence DESC")
	} else {
		query = query.Where("id = ?", id)
	}
	err := query.Take(&item).Error
	return item, err
}

func (s *Store) CreateDeviceBackup(ctx context.Context, item DeviceBackup) error {
	return s.db.WithContext(ctx).Create(&item).Error
}

func (s *Store) DeleteDeviceBackup(ctx context.Context, project, credential, id string) error {
	result := s.deviceBackups(ctx, project, credential).Where("id = ?", id).Delete(&DeviceBackup{})
	if result.Error == nil && result.RowsAffected == 0 {
		return ErrNotFound
	}
	return result.Error
}

type BackupDevice struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Revoked         *int64 `json:"revoked"`
	Count           int    `json:"count"`
	Size            int64  `json:"size"`
	Latest          *int64 `json:"latest"`
	SoftwareVersion string `json:"softwareVersion"`
}

type BackupTotals struct {
	Devices     int   `json:"devices"`
	WithBackups int   `json:"withBackups"`
	Count       int   `json:"count"`
	Size        int64 `json:"size"`
}

// A hidden, revoked key still owns its remaining backups. Keep them accessible
// to the administrator until the last one is deleted.
func (s *Store) backupDevices(ctx context.Context, project string) *gorm.DB {
	stats := s.db.WithContext(ctx).Model(&DeviceBackup{}).Where("project = ?", project).
		Select("credential_id, COUNT(*) AS copies, SUM(size) AS bytes, MAX(sequence) AS newest").Group("credential_id")
	return s.db.WithContext(ctx).Table("credentials AS c").
		Joins("LEFT JOIN (?) AS b ON b.credential_id = c.id", stats).
		Where("c.project = ? AND c.kind = 'client' AND (c.hidden_at IS NULL OR b.copies IS NOT NULL)", project)
}

func (s *Store) BackupTotals(ctx context.Context, project string) (BackupTotals, error) {
	var v BackupTotals
	err := s.backupDevices(ctx, project).
		Select("COUNT(*) AS devices, COUNT(b.copies) AS with_backups, COALESCE(SUM(b.copies), 0) AS count, COALESCE(SUM(b.bytes), 0) AS size").
		Scan(&v).Error
	return v, err
}

func (s *Store) BackupDevices(ctx context.Context, project, status string, offset, limit int) ([]BackupDevice, error) {
	items := make([]BackupDevice, 0, limit)
	query := s.backupDevices(ctx, project)
	switch status {
	case "with":
		query = query.Where("b.copies IS NOT NULL")
	case "empty":
		query = query.Where("b.copies IS NULL")
	case "revoked":
		query = query.Where("c.revoked IS NOT NULL")
	}
	err := query.Joins("LEFT JOIN device_backups AS d ON d.sequence = b.newest").
		Select("c.id, c.name, c.revoked, b.copies AS count, b.bytes AS size, d.created AS latest, d.software_version").
		Order("b.newest DESC, c.created DESC, c.id DESC").Offset(offset).Limit(limit).Scan(&items).Error
	return items, err
}
