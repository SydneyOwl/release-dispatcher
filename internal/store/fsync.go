package store

import (
	"os"
	"runtime"
)

// SyncDir makes new directory entries durable. Windows cannot open a
// directory for flushing, and its file systems persist entries on their own.
func SyncDir(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
