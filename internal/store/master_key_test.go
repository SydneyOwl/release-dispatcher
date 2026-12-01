package store

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestMasterKeyIsSharedAcrossStartsAndRequiredForExistingData(t *testing.T) {
	data := t.TempDir()
	var keys [2][]byte
	var starts sync.WaitGroup
	for i := range keys {
		starts.Go(func() {
			key, err := MasterKey(data)
			if err != nil {
				t.Error(err)
				return
			}
			keys[i] = key
		})
	}
	starts.Wait()
	if len(keys[0]) != masterKeySize || !bytes.Equal(keys[0], keys[1]) {
		t.Fatal("concurrent starts must use the same key")
	}
	path := filepath.Join(data, masterKeyFilename)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("master key must have private permissions")
	}
	db, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	key, err := MasterKey(data)
	if err != nil || !bytes.Equal(key, keys[0]) {
		t.Fatal("restart must reuse the existing key")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := MasterKey(data); err == nil {
		t.Fatal("must not replace a missing key for an existing database")
	}
}
