package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bookpress/internal/atomicfile"
)

type StorageInfo struct {
	DataDir         string `json:"dataDir"`
	ExportsDir      string `json:"exportsDir"`
	PortableDir     string `json:"portableDir"`
	DefaultDir      string `json:"defaultDir"`
	WebViewDir      string `json:"webViewDir"`
	Mode            string `json:"mode"` // "portable" | "custom" | "default"
	BooksBytes      int64  `json:"booksBytes"`
	SourcesBytes    int64  `json:"sourcesBytes"`
	ExportsBytes    int64  `json:"exportsBytes"`
	WebViewBytes    int64  `json:"webViewBytes"`
	BookCount       int    `json:"bookCount"`
	PluginsBytes    int64  `json:"pluginsBytes"`
	PluginDataBytes int64  `json:"pluginDataBytes"`
	ExternalExports bool   `json:"externalExports"`
	CacheInfo
	MigrationNote string `json:"migrationNote,omitempty"`
}

type Store struct {
	mu             sync.RWMutex
	rootDir        string
	mode           string
	settings       AppSettings
	versions       map[string]string
	recoveryErrors map[string]error
}

func DefaultDataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.Getenv("APPDATA")
	}
	return filepath.Join(dir, "PandBooks")
}

func PortableDataDir() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	if realExe, err := filepath.EvalSymlinks(exe); err == nil && realExe != "" {
		exe = realExe
	}
	return filepath.Join(filepath.Dir(exe), "PandBooks-Data")
}

func LocalCacheDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if c, err := os.UserCacheDir(); err == nil && c != "" {
			base = c
		} else {
			base = DefaultDataDir()
		}
	}
	full := filepath.Join(base, "PandBooks")
	_ = os.MkdirAll(full, 0o755)
	return full
}

func WebViewCacheDir() string {
	dir := filepath.Join(LocalCacheDir(), "WebView2")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func pointerFilePath() string {
	return filepath.Join(DefaultDataDir(), "data_dir.txt")
}

func samePath(a, b string) bool {
	ca, err1 := filepath.Abs(filepath.Clean(a))
	cb, err2 := filepath.Abs(filepath.Clean(b))
	if err1 != nil || err2 != nil {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return strings.EqualFold(ca, cb)
}

func isSubPath(parent, child string) bool {
	p, err1 := filepath.Abs(filepath.Clean(parent))
	c, err2 := filepath.Abs(filepath.Clean(child))
	if err1 != nil || err2 != nil {
		return false
	}
	pLower := strings.ToLower(p)
	cLower := strings.ToLower(c)
	if pLower == cLower {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(pLower, sep) {
		pLower += sep
	}
	return strings.HasPrefix(cLower, pLower)
}

// ResolveDataDir resolves the active PandBooks data directory:
// 1. Portable mode: `<exeDir>\PandBooks-Data` if it exists.
// 2. Custom directory stored in `%AppData%\PandBooks\data_dir.txt`.
// 3. Default `%AppData%\PandBooks`.
func ResolveDataDir() (string, string) {
	if pDir := PortableDataDir(); pDir != "" {
		if fi, err := os.Stat(pDir); err == nil && fi.IsDir() {
			_ = os.MkdirAll(filepath.Join(pDir, "books"), 0o755)
			_ = os.MkdirAll(filepath.Join(pDir, "exports"), 0o755)
			return pDir, "portable"
		}
	}

	if raw, err := os.ReadFile(pointerFilePath()); err == nil {
		custom := strings.TrimSpace(string(raw))
		if custom != "" && filepath.IsAbs(custom) {
			if err := os.MkdirAll(custom, 0o755); err == nil {
				_ = os.MkdirAll(filepath.Join(custom, "books"), 0o755)
				_ = os.MkdirAll(filepath.Join(custom, "exports"), 0o755)
				mode := "custom"
				if samePath(custom, DefaultDataDir()) {
					mode = "default"
				}
				return custom, mode
			}
		}
	}

	full := DefaultDataDir()
	_ = os.MkdirAll(full, 0o755)
	_ = os.MkdirAll(filepath.Join(full, "books"), 0o755)
	_ = os.MkdirAll(filepath.Join(full, "exports"), 0o755)
	return full, "default"
}

func AppDataDir() string {
	dir, _ := ResolveDataDir()
	return dir
}

func NewStore(rootDir string) *Store {
	mode := "custom"
	if rootDir == "" {
		rootDir, mode = ResolveDataDir()
	} else if pDir := PortableDataDir(); pDir != "" && samePath(rootDir, pDir) {
		mode = "portable"
	} else if samePath(rootDir, DefaultDataDir()) {
		mode = "default"
	}
	_ = os.MkdirAll(filepath.Join(rootDir, "books"), 0o755)
	_ = os.MkdirAll(filepath.Join(rootDir, "exports"), 0o755)
	s := &Store{rootDir: rootDir, mode: mode, versions: make(map[string]string), recoveryErrors: make(map[string]error)}
	s.recoverPending()
	s.settings = s.loadSettings()
	return s
}

func (s *Store) RootDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rootDir
}

func (s *Store) ExportsDir() string {
	s.mu.RLock()
	custom := strings.TrimSpace(s.settings.ExportsDir)
	root := s.rootDir
	s.mu.RUnlock()
	if custom != "" && filepath.IsAbs(custom) {
		_ = os.MkdirAll(custom, 0o755)
		return custom
	}
	dir := filepath.Join(root, "exports")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func (s *Store) BookDir(bookID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return filepath.Join(s.rootDir, "books", sanitizeID(bookID))
}

func (s *Store) PluginsDir() string {
	s.mu.RLock()
	root := s.rootDir
	s.mu.RUnlock()
	dir := filepath.Join(root, "plugins")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func (s *Store) PluginDataDir(pluginID string) string {
	s.mu.RLock()
	root := s.rootDir
	s.mu.RUnlock()
	dir := filepath.Join(root, "plugins-data", sanitizeID(pluginID))
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func (s *Store) bookDirUnlocked(bookID string) string {
	return filepath.Join(s.rootDir, "books", sanitizeID(bookID))
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func copyFileSafe(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	return atomicfile.Write(dst, func(out io.Writer) error {
		_, err := io.Copy(out, in)
		return err
	})
}

func (s *Store) GetStorageInfo() StorageInfo {
	s.mu.RLock()
	root := s.rootDir
	mode := s.mode
	customExp := strings.TrimSpace(s.settings.ExportsDir)
	s.mu.RUnlock()

	booksDir := filepath.Join(root, "books")
	exportsDir := filepath.Join(root, "exports")
	if customExp != "" && filepath.IsAbs(customExp) {
		exportsDir = customExp
	}
	var booksBytes, sourcesBytes int64
	bookCount := 0
	if entries, err := os.ReadDir(booksDir); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			bDir := filepath.Join(booksDir, ent.Name())
			// Uploads have a working directory before the first book is saved.
			// Count their bytes without inflating the number of books.
			if info, err := os.Lstat(filepath.Join(bDir, "book.json")); err == nil && info.Mode().IsRegular() {
				bookCount++
			}
			_ = filepath.Walk(bDir, func(p string, info os.FileInfo, err error) error {
				if err == nil && info != nil && info.Mode().IsRegular() {
					booksBytes += info.Size()
					low := strings.ToLower(info.Name())
					if strings.HasPrefix(low, "source.") {
						sourcesBytes += info.Size()
					}
				}
				return nil
			})
		}
	}

	// A custom export destination can be a shared directory or even a drive.
	// Do not crawl unrelated contents or count them as library data.
	external := !samePath(exportsDir, filepath.Join(root, "exports"))
	cache := cacheInfo(root, exportsDir)
	return StorageInfo{
		DataDir:         root,
		ExportsDir:      exportsDir,
		PortableDir:     PortableDataDir(),
		DefaultDir:      DefaultDataDir(),
		WebViewDir:      filepath.Join(cache.CacheDir, "WebView2"),
		Mode:            mode,
		BooksBytes:      booksBytes,
		SourcesBytes:    sourcesBytes,
		ExternalExports: external,
		ExportsBytes:    dirSizeBytes(filepath.Join(root, "exports")),
		PluginsBytes:    dirSizeBytes(filepath.Join(root, "plugins")),
		PluginDataBytes: dirSizeBytes(filepath.Join(root, "plugins-data")),
		WebViewBytes:    dirSizeBytes(filepath.Join(cache.CacheDir, "WebView2")),
		CacheInfo:       cache,
		BookCount:       bookCount,
	}
}

func sanitizeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func NewID(prefix string) string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().Unix(), hex.EncodeToString(buf))
}

// Only these hosts are offered in the shelf and accepted by the Windows
// browser launcher. Return a fresh list so callers cannot extend it.
func ZLibrarySites() []string {
	return []string{"z-library.sk", "z-lib.sk", "z-library.gy"}
}

func ensureSettingsDefaults(st *AppSettings) {
	// A dormant setup must never start using a previously saved key or a
	// detected CLI after upgrading. Retain explicit API/CLI configurations.
	switch st.EngineMode {
	case "api", "cli":
	case "":
		if strings.TrimSpace(st.APIKey) != "" {
			st.EngineMode = "api"
		} else if st.CLIProvider != "" || st.CLICommand != "" {
			st.EngineMode = "cli"
		} else {
			st.EngineMode = "off"
		}
	default:
		st.EngineMode = "off"
	}
	if st.CLIProvider == "" {
		st.CLIProvider = "claude"
	}
	if st.Provider == "" {
		st.Provider = "deepseek"
	}
	if preset, ok := Provider(st.Provider); ok {
		if st.BaseURL == "" {
			st.BaseURL = preset.BaseURL
		}
		// Replace the prefilled, retired alias only on unused legacy setups.
		unusedLegacy := st.Provider == "deepseek" && st.Model == "deepseek-chat" && st.APIKey == "" && st.BaseURL == preset.BaseURL && st.EngineMode != "api" && len(st.APIProfiles) == 0
		if st.Model == "" || unusedLegacy {
			st.Model = preset.Model
		}
		if st.APIRegion == "" {
			st.APIRegion = preset.Region
		}
	}
	if st.APISourceLang == "" {
		st.APISourceLang = "auto"
	}
	if st.TargetLang == "" {
		st.TargetLang = "简体中文"
	}
	if st.StylePreset == "" {
		st.StylePreset = "academic"
	}
	if st.Concurrency < 1 {
		st.Concurrency = 3
		if st.EngineMode == "cli" {
			// Each CLI translation worker can start a full desktop-sized process.
			st.Concurrency = 1
		}
	} else if st.Concurrency > 8 {
		st.Concurrency = 8
	}
	if st.BatchMaxChars < 400 {
		st.BatchMaxChars = 2000
	} else if st.BatchMaxChars > 6000 {
		st.BatchMaxChars = 6000
	}
	if st.Temperature <= 0 || st.Temperature > 1.5 {
		st.Temperature = 0.25
	}
	if st.PaddleModel == "" {
		st.PaddleModel = "PaddleOCR-VL-1.8"
	}
	if st.Theme != "dark" && st.Theme != "light" {
		st.Theme = "light"
	}
	if st.ShelfView != "list" {
		st.ShelfView = "covers"
	}
	if st.ShelfSort != "read" && st.ShelfSort != "title" {
		st.ShelfSort = "added"
	}
	if sites := ZLibrarySites(); !slices.Contains(sites, st.ZLibrarySite) {
		st.ZLibrarySite = sites[0]
	}
}

func (s *Store) loadSettings() AppSettings {
	p := filepath.Join(s.rootDir, "settings.json")
	st := AppSettings{MinimizeToTray: true}
	if raw, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(raw, &st)
	} else if errors.Is(err, os.ErrNotExist) {
		// A fresh reader works without any account or third-party program.
		// Detection is a suggestion, never consent to send text to a provider.
		st.EngineMode, st.Concurrency = "off", 1
	}
	ensureSettingsDefaults(&st)
	if st.APIKey == "" {
		st.APIKey, _ = st.savedKey(st.Provider, st.BaseURL, st.APIID)
	}
	return st
}

func (s *Store) GetSettings() AppSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.settings
	st.APIProfiles = maps.Clone(st.APIProfiles)
	st.DisabledPlugins = append([]string(nil), st.DisabledPlugins...)
	return st
}

func (s *Store) SaveSettings(st AppSettings) error {
	return s.UpdateSettings(func(current *AppSettings) { *current = st })
}

func (s *Store) UpdateSettings(edit func(*AppSettings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.settings
	st.DisabledPlugins = append([]string(nil), st.DisabledPlugins...)
	st.APIProfiles = maps.Clone(st.APIProfiles)
	edit(&st)
	ensureSettingsDefaults(&st)
	if err := st.prepareProfiles(s.settings); err != nil {
		return err
	}
	disk := st
	disk.APIKey = ""
	if err := writeJSONAtomic(filepath.Join(s.rootDir, "settings.json"), disk); err != nil {
		return err
	}
	st.DisabledPlugins = append([]string(nil), st.DisabledPlugins...)
	s.settings = st
	return nil
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteBytes(path, data)
}

func (s *Store) ListBooks() ([]BookProject, error) {
	books, _, err := s.Library()
	return books, err
}

// Library reports unreadable projects separately so healthy books remain
// accessible and a recovery problem never looks like an empty bookshelf.
func (s *Store) Library() ([]BookProject, []string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	root := filepath.Join(s.rootDir, "books")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, err
	}
	out := make([]BookProject, 0, len(entries))
	var warnings []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		b, err := s.readBookUnlocked(id)
		if err != nil {
			// The upload handler creates a directory before book.json.
			if os.IsNotExist(err) && s.recoveryErrors[id] == nil {
				if ok, _ := exists(filepath.Join(root, id, "chapters")); !ok {
					continue
				}
			}
			warnings = append(warnings, fmt.Sprintf("%s · %v", id, err))
			continue
		}
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, warnings, nil
}
func (s *Store) GetBook(bookID string) (*BookProject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readBookUnlocked(bookID)
}

func (s *Store) readBookUnlocked(bookID string) (*BookProject, error) {
	if err := s.validateBookID(bookID); err != nil {
		return nil, err
	}
	metaPath := filepath.Join(s.bookDirUnlocked(bookID), "book.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var b BookProject
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	if b.ID != bookID {
		return nil, errors.New("书籍标识与目录不一致")
	}
	if b.Chapters == nil {
		b.Chapters = []ChapterSummary{}
	}
	if b.Glossary == nil {
		b.Glossary = []GlossaryEntry{}
	}
	return &b, nil
}

// GetBookIfChanged returns nil for a known revision. Unchanged status polls
// never read or decode the book (which can contain thousands of glossary terms).
func (s *Store) GetBookIfChanged(id, since string) (*BookProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if since != "" && s.versions[id] == since {
		return nil, nil
	}
	b, err := s.readBookUnlocked(id)
	if err == nil {
		s.versions[id] = b.UpdatedAt.Format(time.RFC3339Nano)
		if s.versions[id] == since {
			return nil, nil
		}
	}
	return b, err
}

func (s *Store) validateBookID(id string) error {
	if id == "" || sanitizeID(id) != id {
		return errors.New("无效的书籍标识")
	}
	return s.recoveryErrors[id]
}

// SaveBook creates a project. Existing projects must be edited with UpdateBook
// so a stale snapshot can never replace newer progress or manual edits.
func (s *Store) SaveBook(b *BookProject) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validateBookID(b.ID); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(s.bookDirUnlocked(b.ID), "book.json")); !os.IsNotExist(err) {
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: %s", os.ErrExist, b.ID)
	}
	return s.writeBookUnlocked(b)
}

// UpdateBook serializes read/modify/write with all chapter and glossary commits.
// Callbacks must only edit the supplied data and must not re-enter Store.
func (s *Store) UpdateBook(id string, edit func(*BookProject) error) (*BookProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.readBookUnlocked(id)
	if err != nil {
		return nil, err
	}
	if err := edit(b); err != nil {
		return nil, err
	}
	if b.ID != id {
		return nil, errors.New("不可更改书籍标识")
	}
	if err := s.writeBookUnlocked(b); err != nil {
		return nil, err
	}
	return b, nil
}

func nextUpdate(last time.Time) time.Time {
	now := time.Now().Round(0)
	if !now.After(last) {
		return last.Add(time.Nanosecond)
	}
	return now
}

func prepareBook(b *BookProject) {
	b.UpdatedAt = nextUpdate(b.UpdatedAt)
	if b.Chapters == nil {
		b.Chapters = []ChapterSummary{}
	}
	if b.Glossary == nil {
		b.Glossary = []GlossaryEntry{}
	}
}

func (s *Store) writeBookUnlocked(b *BookProject) error {
	next := *b
	prepareBook(&next)
	if err := writeJSONAtomic(filepath.Join(s.bookDirUnlocked(b.ID), "book.json"), &next); err != nil {
		return err
	}
	*b = next
	s.versions[b.ID] = b.UpdatedAt.Format(time.RFC3339Nano)
	return nil
}
func (s *Store) DeleteBook(bookID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validateBookID(bookID); err != nil {
		return err
	}
	if err := os.RemoveAll(s.bookDirUnlocked(bookID)); err != nil {
		return err
	}
	delete(s.versions, bookID)
	return nil
}
func (s *Store) GetChapter(bookID string, chapNum int) (*Chapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readChapterUnlocked(bookID, chapNum)
}

func (s *Store) readChapterUnlocked(bookID string, chapNum int) (*Chapter, error) {
	if err := s.validateBookID(bookID); err != nil {
		return nil, err
	}
	p := filepath.Join(s.bookDirUnlocked(bookID), chapterPath(chapNum))
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var ch Chapter
	if err := json.Unmarshal(raw, &ch); err != nil {
		return nil, err
	}
	if ch.Number != chapNum || chapNum <= 0 {
		return nil, errors.New("章节编号与文件不一致")
	}
	return &ch, nil
}
func IsTranslatableBlock(b Block) bool {
	return (b.Type == "paragraph" || b.Type == "blockquote" || b.Type == "heading" || b.Type == "footnote") && strings.TrimSpace(b.Orig) != ""
}

func SummarizeChapter(ch *Chapter) ChapterSummary {
	sum := ChapterSummary{
		Number:    ch.Number,
		TitleOrig: ch.TitleOrig,
		TitleZh:   ch.TitleZh,
		StartPage: ch.StartPage,
		EndPage:   ch.EndPage,
	}
	if ch.ExtractedTitle != "" {
		sum.CorrectedCount++
	}
	for _, blk := range ch.Blocks {
		if !IsTranslatableBlock(blk) {
			continue
		}
		sum.TotalBlocks++
		if blk.Extracted != "" {
			sum.CorrectedCount++
		}
		sum.OrigChars += utf8.RuneCountInString(blk.Orig)
		if strings.TrimSpace(blk.Zh) != "" && (blk.Status == "done" || blk.Status == "edited") {
			sum.TranslatedCount++
			sum.ZhChars += utf8.RuneCountInString(blk.Zh)
		}
		if blk.Status == "error" {
			sum.ErrorCount++
		}
	}
	return sum
}

func RecomputeBookTotals(b *BookProject) {
	var tot, done, origC, zhC int
	for _, c := range b.Chapters {
		tot += c.TotalBlocks
		done += c.TranslatedCount
		origC += c.OrigChars
		zhC += c.ZhChars
	}
	b.TotalBlocks = tot
	b.TranslatedCount = done
	b.OrigChars = origC
	b.ZhChars = zhC
}

// MergeGlossary atomically merges newly discovered glossary terms into book.json
// without overwriting any existing entries or clobbering concurrent chapter saves.
func (s *Store) MergeGlossary(bookID string, incoming []GlossaryEntry) ([]GlossaryEntry, int, error) {
	if len(incoming) == 0 {
		b, err := s.GetBook(bookID)
		if err != nil {
			return nil, 0, err
		}
		return b.Glossary, 0, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	b, err := s.readBookUnlocked(bookID)
	if err != nil {
		return nil, 0, err
	}

	added := b.MergeGlossary(incoming)
	if added > 0 {
		if err := s.writeBookUnlocked(b); err != nil {
			return nil, 0, err
		}
	}
	return b.Glossary, added, nil
}

// MergeGlossary can also be used inside an UpdateChapter callback to publish
// a translated batch and its terminology in the same commit.
func (b *BookProject) MergeGlossary(incoming []GlossaryEntry) int {
	if len(incoming) == 0 {
		return 0
	}
	seen := make(map[string]bool, len(b.Glossary))
	for _, g := range b.Glossary {
		k := strings.ToLower(strings.TrimSpace(g.Source))
		if k != "" {
			seen[k] = true
		}
	}

	added := 0
	for _, g := range incoming {
		src := strings.TrimSpace(g.Source)
		dst := strings.TrimSpace(g.Target)
		if src == "" || dst == "" {
			continue
		}
		if utf8.RuneCountInString(src) > 60 || utf8.RuneCountInString(dst) > 60 {
			continue
		}
		if strings.ContainsAny(src, "<>\n\r") || strings.ContainsAny(dst, "<>\n\r") {
			continue
		}
		key := strings.ToLower(src)
		if seen[key] {
			continue
		}
		seen[key] = true
		b.Glossary = append(b.Glossary, GlossaryEntry{
			Source: src,
			Target: dst,
			Note:   strings.TrimSpace(g.Note),
		})
		added++
	}

	return added
}
