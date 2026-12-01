package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

// Uploads finish well within this age, so older staging files were abandoned.
const staleUploadAge = 24 * time.Hour

type ArtifactCollection struct {
	Removed int
	Bytes   int64
}

// CollectArtifacts removes artifact files that no release references, plus
// abandoned upload staging files. Uploads publish blobs inside a write
// transaction, so checking and removing inside one keeps new blobs safe.
func CollectArtifacts(ctx context.Context, db *store.Store, dir string, now time.Time) (ArtifactCollection, error) {
	var result ArtifactCollection
	err := db.Transaction(ctx, func(tx *store.Store) error {
		digests, err := tx.ReferencedArtifacts(ctx)
		if err != nil {
			return err
		}
		referenced := make(map[string]bool, len(digests))
		for _, digest := range digests {
			referenced[digest] = true
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			orphan := digestPattern.MatchString(name) && !referenced[name]
			abandoned := strings.HasPrefix(name, ".upload-") && now.Sub(info.ModTime()) > staleUploadAge
			if !info.Mode().IsRegular() || (!orphan && !abandoned) {
				continue
			}
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			result.Removed++
			result.Bytes += info.Size()
		}
		return nil
	})
	return result, err
}
