package store

import (
	"archive/tar"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Backup writes a tar archive of the master key, a consistent database snapshot
// and every artifact the snapshot references. Extracting it into an empty data
// directory restores the service.
func (s *Store) Backup(ctx context.Context, data string, w io.Writer, warn func(string)) error {
	staging, err := os.MkdirTemp(data, ".backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	snapshotPath := filepath.Join(staging, databaseFilename)
	if err := s.db.WithContext(ctx).Exec("VACUUM INTO ?", snapshotPath).Error; err != nil {
		return fmt.Errorf("snapshot database: %w", err)
	}
	snapshot, err := Open(staging)
	if err != nil {
		return err
	}
	digests, err := snapshot.ReferencedArtifacts(ctx)
	if closeErr := snapshot.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}

	files := [][2]string{{masterKeyFilename, filepath.Join(data, masterKeyFilename)}, {databaseFilename, snapshotPath}}
	for _, digest := range digests {
		if raw, err := hex.DecodeString(digest); err != nil || len(raw) != 32 {
			return fmt.Errorf("invalid artifact digest %q in database", digest)
		}
		// Links pin each file, so a draft deleted while the archive streams cannot remove it.
		pinned := filepath.Join(staging, "artifacts", digest)
		if err := os.Link(filepath.Join(data, "artifacts", digest), pinned); errors.Is(err, os.ErrNotExist) {
			warn("artifact " + digest + " is missing and was not backed up")
			continue
		} else if err != nil {
			return err
		}
		files = append(files, [2]string{"artifacts/" + digest, pinned})
	}

	archive := tar.NewWriter(w)
	for _, file := range files {
		if err := addTarFile(archive, file[0], file[1]); err != nil {
			return err
		}
	}
	return archive.Close()
}

func addTarFile(archive *tar.Writer, name, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	header := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0600, Size: info.Size(), ModTime: info.ModTime()}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.Copy(archive, file)
	return err
}
