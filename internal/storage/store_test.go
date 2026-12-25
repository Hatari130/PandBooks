package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateDataDirAndStorageInfo(t *testing.T) {
	src := filepath.Join(t.TempDir(), "old_data")
	dst := filepath.Join(t.TempDir(), "new_data")

	st := NewStore(src)
	bk := &BookProject{
		ID:           "bk_mig_1",
		TitleOrig:    "Sample Book",
		SourceFormat: "epub",
	}
	if err := st.SaveBook(bk); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.BookDir(bk.ID), "source.epub"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	info1 := st.GetStorageInfo()
	if info1.BookCount != 1 || info1.SourcesBytes != 4096 {
		t.Fatalf("unexpected initial storage info: %+v", info1)
	}

	// Ensure migrating into a nested child directory is rejected
	if _, err := st.MigrateDataDir(filepath.Join(src, "nested"), false); err == nil {
		t.Fatalf("expected error for nested migration target")
	}

	// Perform clean migration (note: restore pointer file afterward if it existed)
	ptrPath := pointerFilePath()
	origPtr, origPtrErr := os.ReadFile(ptrPath)
	t.Cleanup(func() {
		if origPtrErr == nil {
			_ = os.WriteFile(ptrPath, origPtr, 0o644)
		} else {
			_ = os.Remove(ptrPath)
		}
	})

	info2, err := st.MigrateDataDir(dst, false)
	if err != nil {
		t.Fatalf("MigrateDataDir failed: %v", err)
	}
	if !samePath(info2.DataDir, dst) || info2.BookCount != 1 || info2.SourcesBytes != 4096 {
		t.Fatalf("unexpected migrated storage info: %+v", info2)
	}
	if _, err := os.Stat(filepath.Join(dst, "books", bk.ID, "source.epub")); err != nil {
		t.Fatalf("migrated source.epub missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "books")); !os.IsNotExist(err) {
		t.Fatalf("old books dir should have been cleaned after migration")
	}
}
