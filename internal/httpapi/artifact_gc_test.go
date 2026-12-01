package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

func TestCollectArtifactsRemovesOnlyUnreferencedFiles(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := filepath.Join(data, "artifacts")
	kept, orphan := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if _, err := db.CreateProject(ctx, store.Project{Slug: "desk", Name: "Desk", Target: "linux-x64", Created: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateRelease(ctx, store.Release{Project: "desk", Tag: "v1.0.0", Build: 1000000, Digest: kept, Size: 4}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	files := map[string]time.Time{kept: now, orphan: now, ".upload-old": now.Add(-2 * staleUploadAge), ".upload-new": now, "notes.txt": now}
	for name, modified := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	result, err := CollectArtifacts(ctx, db, dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 2 || result.Bytes != 8 {
		t.Fatalf("removed %d files (%d bytes), want 2 files (8 bytes)", result.Removed, result.Bytes)
	}
	for name := range files {
		_, err := os.Stat(filepath.Join(dir, name))
		gone := os.IsNotExist(err)
		if gone != (name == orphan || name == ".upload-old") {
			t.Fatalf("%s: removed=%v", name, gone)
		}
	}
}
