package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

const masterKeySize = 32
const masterKeyFilename = "master-key"

func MasterKey(data string) ([]byte, error) {
	if err := os.MkdirAll(data, 0700); err != nil {
		return nil, fmt.Errorf("prepare data directory: %w", err)
	}
	key, err := loadOrCreateMasterKey(data)
	if err != nil {
		return nil, fmt.Errorf("master key: %w", err)
	}
	// This also makes the directory entry durable when a concurrent process just created it.
	if err := SyncDir(data); err != nil {
		return nil, fmt.Errorf("sync data directory: %w", err)
	}
	return key, nil
}

func loadOrCreateMasterKey(data string) ([]byte, error) {
	path := filepath.Join(data, masterKeyFilename)
	key, err := readMasterKey(path)
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}

	if _, err := os.Lstat(filepath.Join(data, databaseFilename)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return nil, err
		}
		// Another process may have finished creating the key and opened SQLite in the meantime.
		key, err := readMasterKey(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("missing from existing data directory; restore master-key from backup")
		}
		return key, err
	}

	key = make([]byte, masterKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(data, ".master-key-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(key); err != nil {
		return nil, err
	}
	if err := file.Sync(); err != nil {
		return nil, err
	}
	// Linking an already-synced file publishes it atomically without replacing an existing key.
	if err := os.Link(file.Name(), path); errors.Is(err, os.ErrExist) {
		return readMasterKey(path)
	} else if err != nil {
		return nil, err
	}
	return key, nil
}

func readMasterKey(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	// Windows reports ACL-protected files as 0666, so the mode bits carry no privacy information there.
	private := runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
	if !info.Mode().IsRegular() || !private || info.Size() != masterKeySize {
		return nil, errors.New("master-key must be a private regular file containing 32 bytes")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	key := make([]byte, masterKeySize)
	if _, err := io.ReadFull(file, key); err != nil {
		return nil, err
	}
	return key, nil
}
