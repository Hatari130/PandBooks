package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"bookpress/internal/atomicfile"
)

// WebView2 owns the profiles. The reader and the catalog have separate
// account data. Never infer disposable space from the size of a profile.
const (
	cacheLimit  int64 = 64 << 20
	clearMarker       = ".clear-browser-cache"
	markerValue       = "PandBooks cache v1\n"
)

type CacheInfo struct {
	CacheDir          string `json:"cacheDir"`
	CatalogDir        string `json:"catalogDir"`
	CatalogBytes      int64  `json:"catalogBytes"`
	ReaderCacheBytes  int64  `json:"readerCacheBytes"`
	CatalogCacheBytes int64  `json:"catalogCacheBytes"`
	CacheLimitBytes   int64  `json:"cacheLimitBytes"`
	CacheQueued       bool   `json:"cacheQueued"`
	CLIWorkspaceDir   string `json:"cliWorkspaceDir"`
	CLIWorkspaceBytes int64  `json:"cliWorkspaceBytes"`
}

// Never include a profile root, the whole Default directory, service workers,
// history, Cookies, Local Storage, IndexedDB, downloads or legacy user data.
var transientPaths = []string{
	"ShaderCache", "GrShaderCache", "GraphiteDawnCache", "GPUPersistentCache",
	"component_crx_cache", "extensions_crx_cache",
	"Default/Cache", "Default/Code Cache", "Default/GPUCache",
	"Default/DawnGraphiteCache", "Default/DawnWebGPUCache",
}

func CLIWorkspaceDir() string { return filepath.Join(os.TempDir(), "PandBooks-CLI") }

func realDirectory(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir() && fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0
}

func clearRequested(base string) bool {
	path := filepath.Join(base, clearMarker)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != int64(len(markerValue)) {
		return false
	}
	raw, err := os.ReadFile(path)
	return err == nil && string(raw) == markerValue
}

// This marker is machine-local even with a portable library. Settings updates,
// migrations and clearing account data cannot change this one-shot request.
func SetCacheCleanup(enabled bool) error {
	base := LocalCacheDir()
	if !realDirectory(base) {
		return errors.New("无法使用本机缓存目录")
	}
	marker := filepath.Join(base, clearMarker)
	if _, err := os.Lstat(marker); err == nil {
		if !clearRequested(base) {
			return errors.New("缓存清理标记异常，已保留原文件")
		}
		if !enabled {
			return os.Remove(marker)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !enabled {
		return nil
	}
	return atomicfile.WriteBytes(marker, []byte(markerValue))
}

type browserCache struct {
	reader, catalog int64
	paths           []string
}

// Only fixed paths are eligible. Walk from the profile root, rejecting
// junctions and links even when they point back inside the profile.
func inspectCaches(base, library, exports string) browserCache {
	var result browserCache
	if !realDirectory(base) {
		return result
	}
	protected := []string{library, exports}
	for _, p := range []string{library, exports} {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			protected = append(protected, real)
		}
	}
	for _, profile := range []string{"WebView2", "ZLibrary"} {
		for _, leaf := range transientPaths {
			path := filepath.Join(base, profile, "EBWebView", filepath.FromSlash(leaf))
			if !disposableDirectory(base, path, protected) {
				continue
			}
			size := dirSizeBytes(path)
			result.paths = append(result.paths, path)
			if profile == "WebView2" {
				result.reader += size
			} else {
				result.catalog += size
			}
		}
	}
	return result
}

func disposableDirectory(base, path string, protected []string) bool {
	if !isSubPath(base, path) || samePath(base, path) {
		return false
	}
	for dir := path; !samePath(dir, base); dir = filepath.Dir(dir) {
		if !realDirectory(dir) || dir == filepath.Dir(dir) {
			return false
		}
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, p := range protected {
		if p != "" && (isSubPath(real, p) || isSubPath(p, real) || isSubPath(path, p) || isSubPath(p, path)) {
			return false
		}
	}
	return true
}

func cacheInfo(library, exports string) CacheInfo {
	base := LocalCacheDir()
	web := inspectCaches(base, library, exports)
	catalog := filepath.Join(base, "ZLibrary")
	cli := CLIWorkspaceDir()
	return CacheInfo{
		CacheDir: base, CatalogDir: catalog, CatalogBytes: dirSizeBytes(catalog),
		ReaderCacheBytes: web.reader, CatalogCacheBytes: web.catalog,
		CacheLimitBytes: cacheLimit, CacheQueued: clearRequested(base),
		CLIWorkspaceDir: cli, CLIWorkspaceBytes: dirSizeBytes(cli),
	}
}

// Run once under the desktop single-instance lock, before WebView2 starts.
// A partial failure leaves the request in place for the next launch.
func (s *Store) TrimWebViewCache() error {
	base := LocalCacheDir()
	st := s.GetSettings()
	root := s.RootDir()
	exports := st.ExportsDir
	if !filepath.IsAbs(exports) {
		exports = filepath.Join(root, "exports")
	}
	web := inspectCaches(base, root, exports)
	queued := clearRequested(base)
	if !queued && web.reader+web.catalog <= cacheLimit {
		return nil
	}
	var failures []error
	for _, path := range web.paths {
		if err := clearCacheFiles(path); err != nil {
			failures = append(failures, err)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	if queued {
		return SetCacheCleanup(false)
	}
	return nil
}

// Remove ordinary files below one approved cache leaf. Retain links and
// special files. Root methods constrain all writes to this one subtree.
func clearCacheFiles(path string) error {
	if !realDirectory(path) {
		return errors.New("缓存目录已变化")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	var files, dirs []string
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if entry.IsDir() {
			dirs = append(dirs, filepath.FromSlash(name))
		} else if entry.Type().IsRegular() {
			files = append(files, filepath.FromSlash(name))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, name := range files {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = root.Remove(dirs[i])
	} // Empty directories only.
	return nil
}
