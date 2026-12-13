package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	_ "modernc.org/sqlite"
)

const databaseFilename = "release-dispatcher.sqlite"

var ErrNotFound = gorm.ErrRecordNotFound

type Store struct{ db *gorm.DB }

func Open(data string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(data, "artifacts"), 0700); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(data, databaseFilename))
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	// SQLite URIs need forward slashes and a leading slash before a Windows drive letter.
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	dsn := url.URL{Scheme: "file", Path: uriPath, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_txlock=immediate"}
	db, err := gorm.Open(sqlite.New(sqlite.Config{DriverName: "sqlite", DSN: dsn.String()}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	connection, err := db.DB()
	if err != nil {
		return nil, err
	}
	connection.SetMaxOpenConns(1)
	if err := migrateProjectTargets(db); err != nil {
		connection.Close()
		return nil, fmt.Errorf("migrate project targets: %w", err)
	}
	s := &Store{db: db}
	if err := db.AutoMigrate(&Admin{}, &SetupCode{}, &Session{}, &Project{}, &Credential{}, &DeviceBackup{}, &Release{}, &ReleaseShare{}, &SigningKey{}, &Activity{}, &GlobalSettings{}, &GitHubBinding{}); err != nil {
		connection.Close()
		return nil, fmt.Errorf("initialize storage: %w", err)
	}
	return s, nil
}

func migrateProjectTargets(db *gorm.DB) error {
	const legacyConstraint = "chk_projects_target"
	if !db.Migrator().HasConstraint(&Project{}, legacyConstraint) {
		return nil
	}
	// SQLite rebuilds the project table to drop its two-target constraint. Keep
	// the referencing tables intact and restore FK enforcement on the same connection.
	return db.Connection(func(conn *gorm.DB) error {
		if err := conn.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
			return err
		}
		err := conn.Migrator().DropConstraint(&Project{}, legacyConstraint)
		return errors.Join(err, conn.Exec("PRAGMA foreign_keys = ON").Error)
	})
}

func (s *Store) Close() error {
	connection, err := s.db.DB()
	if err != nil {
		return err
	}
	return connection.Close()
}

func (s *Store) Transaction(ctx context.Context, f func(*Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return f(&Store{db: tx}) })
}

func exists(query *gorm.DB) (bool, error) {
	var count int64
	err := query.Count(&count).Error
	return count != 0, err
}

func (s *Store) Ping(ctx context.Context) error {
	connection, err := s.db.DB()
	if err != nil {
		return err
	}
	return connection.PingContext(ctx)
}
