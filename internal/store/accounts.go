package store

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Store) Admin(ctx context.Context) (Admin, error) {
	var admin Admin
	err := s.db.WithContext(ctx).Take(&admin, 1).Error
	return admin, err
}

func (s *Store) HasAdmin(ctx context.Context) (bool, error) {
	return exists(s.db.WithContext(ctx).Model(&Admin{}))
}

func (s *Store) CreateAdmin(ctx context.Context, admin Admin) error {
	return s.db.WithContext(ctx).Create(&admin).Error
}

// ChangePassword replaces the password only if it is still the one the caller verified.
func (s *Store) ChangePassword(ctx context.Context, previousHash, salt, hash []byte) (bool, error) {
	result := s.db.WithContext(ctx).Model(&Admin{}).Where(map[string]any{"id": 1}).Where(clause.Eq{Column: "password_hash", Value: previousHash}).
		Updates(map[string]any{"password_salt": salt, "password_hash": hash})
	return result.RowsAffected == 1, result.Error
}

func (s *Store) DeleteAdmin(ctx context.Context) error {
	return s.db.WithContext(ctx).Delete(&Admin{}, 1).Error
}

func (s *Store) PutSetupCode(ctx context.Context, code SetupCode) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"digest", "expires"}),
	}).Create(&code).Error
}

func (s *Store) ValidSetupCode(ctx context.Context, digest []byte, now int64) (bool, error) {
	return exists(s.db.WithContext(ctx).Model(&SetupCode{}).Where(map[string]any{"id": 1}).Where(clause.Eq{Column: "digest", Value: digest}).Where(clause.Gt{Column: "expires", Value: now}))
}

func (s *Store) DeleteSetupCode(ctx context.Context) error {
	return s.db.WithContext(ctx).Delete(&SetupCode{}, 1).Error
}

func (s *Store) sessions(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&Session{})
}

func (s *Store) ValidSession(ctx context.Context, digest []byte, now int64) (bool, error) {
	return exists(s.sessions(ctx).Where(clause.Eq{Column: "digest", Value: digest}).Where(clause.Gt{Column: "expires", Value: now}))
}

func (s *Store) DeleteSession(ctx context.Context, digest []byte) error {
	return s.sessions(ctx).Where(clause.Eq{Column: "digest", Value: digest}).Delete(&Session{}).Error
}

func (s *Store) DeleteAllSessions(ctx context.Context) error {
	return s.sessions(ctx).Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&Session{}).Error
}

func (s *Store) DeleteOtherSessions(ctx context.Context, digest []byte) error {
	return s.sessions(ctx).Where(clause.Neq{Column: "digest", Value: digest}).Delete(&Session{}).Error
}

func (s *Store) CreateSession(ctx context.Context, session Session, now int64) error {
	if err := s.sessions(ctx).Where(clause.Lte{Column: "expires", Value: now}).Delete(&Session{}).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).Create(&session).Error
}

func (s *Store) SetPendingTOTP(ctx context.Context, digest, secret []byte, until *int64) error {
	return s.sessions(ctx).Where(clause.Eq{Column: "digest", Value: digest}).Updates(map[string]any{"pending_totp": secret, "pending_until": until}).Error
}

func (s *Store) PendingTOTP(ctx context.Context, digest []byte, now int64) ([]byte, error) {
	var session Session
	err := s.sessions(ctx).Where(clause.Eq{Column: "digest", Value: digest}).Where(clause.Gt{Column: "pending_until", Value: now}).Select("PendingTOTP").Take(&session).Error
	return session.PendingTOTP, err
}

func (s *Store) AdvanceTOTP(ctx context.Context, secret []byte, counter int64) (bool, error) {
	result := s.db.WithContext(ctx).Model(&Admin{}).Where(map[string]any{"id": 1}).Where(clause.Eq{Column: "totp", Value: secret}).
		Where(clause.Lt{Column: "last_counter", Value: counter}).Update("last_counter", counter)
	return result.RowsAffected == 1, result.Error
}

// ChangeTOTP is called inside a write transaction together with session invalidation.
func (s *Store) ChangeTOTP(ctx context.Context, previous, next []byte, counter int64) (bool, error) {
	var current any
	if previous != nil {
		current = previous
	}
	query := s.db.WithContext(ctx).Model(&Admin{}).Where(map[string]any{"id": 1}).Where(clause.Eq{Column: "totp", Value: current})
	lastCounter := counter
	if next == nil {
		query = query.Where(clause.Lt{Column: "last_counter", Value: counter})
		lastCounter = -1
	}
	result := query.Updates(map[string]any{"totp": next, "last_counter": lastCounter})
	return result.RowsAffected == 1, result.Error
}
