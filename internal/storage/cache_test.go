package storage

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCacheInfoAndSingleUseCleanup(t *testing.T) {
	isolatedConfig(t)
	tmp := t.TempDir()
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(key, tmp)
	}
	if !samePath(filepath.Dir(CLIWorkspaceDir()), tmp) {
		t.Fatal("CLI test workspace must stay inside the test temp directory")
	}
	store := NewStore(t.TempDir())
	local := LocalCacheDir()
	protected := []string{
		filepath.Join(store.RootDir(), "books", "bk_one", "source.pdf"),
		filepath.Join(store.RootDir(), "plugins", "pack", "plugin.json"),
		filepath.Join(store.RootDir(), "plugins-data", "ai-assistant", "history.json"),
		filepath.Join(store.RootDir(), "exports", "one.epub"),
		filepath.Join(DefaultDataDir(), "WebView2", "legacy.bin"),
		filepath.Join(local, "ZLibrary", "signed-in.json"),
		filepath.Join(local, "ZLibrary", "EBWebView", "Default", "Network", "Cookies"),
		filepath.Join(local, "WebView2", "EBWebView", "Default", "Local Storage", "log"),
		filepath.Join(local, "WebView2", "EBWebView", "Default", "CacheUser", "notes"),
		filepath.Join(CLIWorkspaceDir(), "task-active", "keep.txt"),
	}
	for _, p := range protected {
		writeSample(t, p, "keep")
	}
	wipe := []string{
		filepath.Join(local, "WebView2", "EBWebView", "Default", "Cache", "Cache_Data", "foo"),
		filepath.Join(local, "ZLibrary", "EBWebView", "Default", "Code Cache", "js", "bar"),
		filepath.Join(local, "ZLibrary", "EBWebView", "ShaderCache", "blob"),
	}
	for _, p := range wipe {
		writeSample(t, p, "wipe")
	}
	got := store.GetStorageInfo()
	if got.BookCount != 0 || got.ReaderCacheBytes != 4 || got.CatalogCacheBytes != 8 || got.CatalogBytes != 16 || got.WebViewBytes != 12 ||
		got.PluginsBytes != 4 || got.PluginDataBytes != 4 || got.ExportsBytes != 4 || got.SourcesBytes != 4 || got.CacheQueued ||
		got.CLIWorkspaceBytes != 4 || got.CacheLimitBytes != 64<<20 {
		t.Fatalf("unexpected info %+v", got)
	}
	if err := SetCacheCleanup(true); err != nil {
		t.Fatal(err)
	}
	if !store.GetStorageInfo().CacheQueued {
		t.Fatal("missing plan")
	}
	if err := SetCacheCleanup(false); err != nil {
		t.Fatal(err)
	}
	if err := store.TrimWebViewCache(); err != nil {
		t.Fatal(err)
	}
	for _, p := range wipe {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetCacheCleanup(true); err != nil {
		t.Fatal(err)
	}
	if err := NewStore(store.RootDir()).TrimWebViewCache(); err != nil {
		t.Fatal(err)
	}
	for _, p := range wipe {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("not cleaned", p)
		}
	}
	for _, p := range protected {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep" {
			t.Fatalf("changed %s: %v", p, err)
		}
	}
	got = store.GetStorageInfo()
	if got.CacheQueued || got.ReaderCacheBytes+got.CatalogCacheBytes != 0 {
		t.Fatalf("plan not consumed %+v", got)
	}
}

func TestCacheLimitAndExternalDestinations(t *testing.T) {
	isolatedConfig(t)
	local := LocalCacheDir()
	store := NewStore(t.TempDir())
	protected := filepath.Join(local, "WebView2", "EBWebView", "Default", "Cache", "other")
	if err := store.UpdateSettings(func(st *AppSettings) { st.ExportsDir = protected }); err != nil {
		t.Fatal(err)
	}
	writeSample(t, filepath.Join(protected, "mine.pdf"), "keep")
	huge := filepath.Join(local, "ZLibrary", "EBWebView", "Default", "Cache", "test")
	writeSample(t, huge, "start")
	if err := os.Truncate(huge, cacheLimit+1); err != nil {
		t.Fatal(err)
	}
	if info := store.GetStorageInfo(); !info.ExternalExports || info.ExportsBytes != 0 || info.ReaderCacheBytes != 0 {
		t.Fatal(info)
	}
	if err := store.TrimWebViewCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(huge); !os.IsNotExist(err) {
		t.Fatal("cache threshold ignored")
	}
	if _, err := os.Stat(filepath.Join(protected, "mine.pdf")); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(local, clearMarker)
	writeSample(t, unknown, "unknown")
	for _, enabled := range []bool{true, false} {
		if err := SetCacheCleanup(enabled); err == nil {
			t.Fatal("accepted unrelated marker")
		}
	}
	if b, _ := os.ReadFile(unknown); string(b) != "unknown" {
		t.Fatal("replaced unrelated marker")
	}
}

func TestCacheRejectsLinks(t *testing.T) {
	isolatedConfig(t)
	store := NewStore(t.TempDir())
	outside := t.TempDir()
	writeSample(t, filepath.Join(outside, "Cache", "file"), "keep")
	dir := filepath.Join(WebViewCacheDir(), "EBWebView")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "Default")
	if err := os.Symlink(outside, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Skip(err)
		}
		// Creating a local NTFS junction does not require Developer Mode.
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", `$ErrorActionPreference="Stop"; New-Item -ItemType Junction -Path $env:PB_TEST_LINK -Target $env:PB_TEST_TARGET | Out-Null`)
		cmd.Env = append(os.Environ(), "PB_TEST_LINK="+link, "PB_TEST_TARGET="+outside)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("junction unavailable: %s", out)
		}
	}
	defer os.Remove(link)
	if err := SetCacheCleanup(true); err != nil {
		t.Fatal(err)
	}
	if err := store.TrimWebViewCache(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "Cache", "file")); string(b) != "keep" {
		t.Fatal("followed link")
	}
}
