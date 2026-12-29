package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFreshReaderNeedsNoAutomaticTool(t *testing.T) {
	isolatedConfig(t)
	dir := t.TempDir()
	s := NewStore(dir)
	if st := s.GetSettings(); st.EngineMode != "off" || st.Concurrency != 1 {
		t.Fatal("new reader must not choose a provider")
	}
	path := filepath.Join(dir, "settings.json")
	legacy := []byte(`{"engineMode":"manual","manualTarget":"workbuddy","provider":"custom","baseUrl":"http://127.0.0.1:4444","model":"existing","cliProvider":"codex","theme":"dark"}`)
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	s = NewStore(dir)
	st := s.GetSettings()
	if st.EngineMode != "off" || st.Model != "existing" || st.CLIProvider != "codex" || st.Theme != "dark" {
		t.Fatal("legacy preferences lost or connected without user action")
	}
	if err := s.UpdateSettings(func(st *AppSettings) { st.EInk = true }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("manualTarget")) || NewStore(dir).GetSettings().EngineMode != "off" {
		t.Fatal("retired mode survived settings migration", err)
	}
	if err := s.SaveSettings(AppSettings{EngineMode: "cli", CLIProvider: "codex"}); err != nil {
		t.Fatal(err)
	}
	if st := NewStore(dir).GetSettings(); st.EngineMode != "cli" || st.CLIProvider != "codex" {
		t.Fatal("existing settings changed")
	}
}

func TestLibraryThemeDefaultAndPersistence(t *testing.T) {
	isolatedConfig(t)
	dir := t.TempDir()
	store := NewStore(dir)
	if got := store.GetSettings(); got.Theme != "light" || got.EInk {
		t.Fatalf("new library theme = %q, eInk = %t", got.Theme, got.EInk)
	}
	for _, ink := range []bool{true, false} {
		for _, theme := range []string{"dark", "light"} {
			if err := store.UpdateSettings(func(st *AppSettings) {
				st.Theme, st.EInk = theme, ink
			}); err != nil {
				t.Fatal(err)
			}
			got := NewStore(dir).GetSettings()
			if got.Theme != theme || got.EInk != ink {
				t.Fatalf("reopened library theme = %q, eInk = %t, want %q, %t", got.Theme, got.EInk, theme, ink)
			}
		}
	}
}

func TestShelfPreferences(t *testing.T) {
	isolatedConfig(t)
	dir := t.TempDir()
	store := NewStore(dir)
	check := func(view, order string) {
		t.Helper()
		got := NewStore(dir).GetSettings()
		if got.ShelfView != view || got.ShelfSort != order {
			t.Fatalf("reopened shelf = %q / %q, want %q / %q", got.ShelfView, got.ShelfSort, view, order)
		}
	}
	set := func(view, order string) {
		t.Helper()
		if err := store.UpdateSettings(func(st *AppSettings) {
			st.ShelfView, st.ShelfSort = view, order
		}); err != nil {
			t.Fatal(err)
		}
	}
	check("covers", "added")
	set("list", "read")
	check("list", "read")
	set("covers", "title")
	check("covers", "title")
	set("unknown", "unknown")
	check("covers", "added")
}

func TestZLibrarySitePreference(t *testing.T) {
	isolatedConfig(t)
	dir := t.TempDir()
	st := NewStore(dir)
	if got := st.GetSettings().ZLibrarySite; got != "z-library.sk" {
		t.Fatalf("default search site = %q", got)
	}
	for _, tc := range []struct{ site, want string }{
		{"z-lib.sk", "z-lib.sk"},
		{"z-library.gy", "z-library.gy"},
		{"z-library.sk.example.org", "z-library.sk"},
		{"", "z-library.sk"},
	} {
		if err := st.UpdateSettings(func(s *AppSettings) { s.ZLibrarySite = tc.site }); err != nil {
			t.Fatal(err)
		}
		if got := NewStore(dir).GetSettings().ZLibrarySite; got != tc.want {
			t.Errorf("reopened site for %q = %q, want %q", tc.site, got, tc.want)
		}
	}
}

func TestMigrateDataDirAndStorageInfo(t *testing.T) {
	isolatedConfig(t)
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
