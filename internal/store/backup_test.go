package store

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupRestoresIntoEmptyDataDirectory(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	key, err := MasterKey(data)
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	content := []byte("artifact bytes")
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	missing := strings.Repeat("f", 64)
	if err := os.WriteFile(filepath.Join(data, "artifacts", digest), content, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateProject(ctx, Project{Slug: "desk", Name: "Desk", Target: "linux-x64", Created: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateCredential(ctx, Credential{ID: "client", Kind: "client", Project: "desk", Digest: []byte("digest")}); err != nil {
		t.Fatal(err)
	}
	backup := DeviceBackup{Project: "desk", CredentialID: "client", BackupMetadata: BackupMetadata{ID: "copy"}, Sealed: []byte("sealed payload")}
	if err := db.CreateDeviceBackup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	for _, v := range []Release{
		{Project: "desk", Tag: "v1.0.0", Build: 1000000, Digest: digest, Size: int64(len(content))},
		{Project: "desk", Tag: "v1.0.1", Build: 1000001, Digest: missing, Size: 1},
	} {
		if _, err := db.CreateRelease(ctx, v); err != nil {
			t.Fatal(err)
		}
	}

	var archive bytes.Buffer
	var warnings []string
	if err := db.Backup(ctx, data, &archive, func(message string) { warnings = append(warnings, message) }); err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], missing) {
		t.Fatalf("expected one warning about the missing artifact, got %q", warnings)
	}
	if entries, _ := filepath.Glob(filepath.Join(data, ".backup-*")); len(entries) != 0 {
		t.Fatal("backup must remove its staging directory")
	}

	restored := t.TempDir()
	reader := tar.NewReader(&archive)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(restored, filepath.FromSlash(header.Name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, os.FileMode(header.Mode)); err != nil {
			t.Fatal(err)
		}
	}
	restoredKey, err := MasterKey(restored)
	if err != nil || !bytes.Equal(restoredKey, key) {
		t.Fatal("the backup must carry the master key")
	}
	copyDB, err := Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	if v, err := copyDB.Release(ctx, "desk", "v1.0.0"); err != nil || v.Digest != digest {
		t.Fatal("the restored database must contain the release")
	}
	if v, err := copyDB.DeviceBackup(ctx, "desk", "client", "latest"); err != nil || v.ID != backup.ID || !bytes.Equal(v.Sealed, backup.Sealed) {
		t.Fatal("the restored database must contain the encrypted device backup")
	}
	if body, err := os.ReadFile(filepath.Join(restored, "artifacts", digest)); err != nil || !bytes.Equal(body, content) {
		t.Fatal("the restored artifact must match the original")
	}
}

func TestExistingProjectGetsOptInBackupDefaults(t *testing.T) {
	data := t.TempDir()
	db, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err := db.CreateProject(ctx, Project{Slug: "existing", Name: "Existing", Target: "esp32"}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateCredential(ctx, Credential{ID: "client", Kind: "client", Project: "existing", Digest: []byte("digest")}); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"enabled", "limit_mib", "keep", "dedupe", "auto_clean"} {
		if err := db.db.Exec("ALTER TABLE projects DROP COLUMN backup_" + col).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.db.Migrator().DropTable(&DeviceBackup{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	p, err := migrated.Project(ctx, "existing")
	if err != nil || p.Backups != DefaultBackupSettings() {
		t.Fatalf("migration: %+v, %v", p, err)
	}
	if _, err := migrated.ActiveCredential(ctx, p.Slug, "client", []byte("digest")); err != nil {
		t.Fatal(err)
	}
}
