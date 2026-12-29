package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func isolatedConfig(t *testing.T) {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
}

func writeSample(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertSample(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("%s: got %q, wanted %q (%v)", path, data, want, err)
	}
}

func TestMigrateProtectsPluginsAndUnrelatedFiles(t *testing.T) {
	isolatedConfig(t)
	st, b := sampleProject(t, 2)
	src, dst := st.RootDir(), t.TempDir()
	if err := st.SaveSettings(AppSettings{Model: "custom-model"}); err != nil {
		t.Fatal(err)
	}
	items := []string{"plugins/custom/plugin.json", "plugins-data/assistant/sessions/a.json", "plugins-data/vocab/vocab.json", "exports/sample.zip"}
	for _, p := range items {
		writeSample(t, filepath.Join(src, p), p)
	}
	writeSample(t, filepath.Join(src, "personal.txt"), "unmanaged")
	writeSample(t, filepath.Join(dst, "unrelated.txt"), "untouched")
	info, err := st.MigrateDataDir(dst, false)
	if err != nil || info.MigrationNote != "" {
		t.Fatalf("migration: %+v %v", info, err)
	}
	for _, p := range items {
		assertSample(t, filepath.Join(dst, p), p)
	}
	assertSample(t, filepath.Join(src, "personal.txt"), "unmanaged")
	assertSample(t, filepath.Join(dst, "unrelated.txt"), "untouched")
	reopened := NewStore(dst)
	if reopened.GetSettings().Model != "custom-model" {
		t.Fatal("settings missing")
	}
	if _, err := reopened.GetChapter(b.ID, 1); err != nil {
		t.Fatal(err)
	}
	assertSample(t, pointerFilePath(), dst+"\n")
}

func TestMigrationCannotOverwriteOrLoseData(t *testing.T) {
	for _, failure := range []string{"before-copy", "after-copy"} {
		t.Run(failure, func(t *testing.T) {
			isolatedConfig(t)
			st, b := sampleProject(t, 1)
			src, dst := st.RootDir(), t.TempDir()
			plugin := "plugins-data/vocab/vocab.json"
			writeSample(t, filepath.Join(src, plugin), "source")
			if failure == "before-copy" {
				writeSample(t, filepath.Join(dst, plugin), "other library")
			} else {
				writeSample(t, filepath.Join(pointerFilePath(), "in-use"), "not a file")
			}
			if _, err := st.MigrateDataDir(dst, false); err == nil {
				t.Fatal("expected migration error")
			}
			if !samePath(st.RootDir(), src) {
				t.Fatal("active store switched after failure")
			}
			if _, err := st.GetChapter(b.ID, 1); err != nil {
				t.Fatal(err)
			}
			assertSample(t, filepath.Join(src, plugin), "source")
			if failure == "before-copy" {
				assertSample(t, filepath.Join(dst, plugin), "other library")
			}
			if _, err := os.Stat(filepath.Join(dst, "books")); !os.IsNotExist(err) {
				t.Fatalf("incomplete books left at destination: %v", err)
			}
		})
	}
}

func TestCleanupOnlyRemovesUnchangedCopies(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	file := filepath.Join(src, "books", "sample", "book.json")
	writeSample(t, file, "first")
	copied, err := stageLibrary(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	writeSample(t, file, "second version")
	extra := filepath.Join(src, "books", "sample", "other.txt")
	writeSample(t, extra, "new")
	if err := cleanCopied(src, copied); err == nil {
		t.Fatal("expected warning for a changed source")
	}
	assertSample(t, file, "second version")
	assertSample(t, extra, "new")
}
