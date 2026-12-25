package storage

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type StorageInfo struct {
	DataDir      string `json:"dataDir"`
	ExportsDir   string `json:"exportsDir"`
	PortableDir  string `json:"portableDir"`
	DefaultDir   string `json:"defaultDir"`
	WebViewDir   string `json:"webViewDir"`
	Mode         string `json:"mode"` // "portable" | "custom" | "default"
	BooksBytes   int64  `json:"booksBytes"`
	SourcesBytes int64  `json:"sourcesBytes"`
	ExportsBytes int64  `json:"exportsBytes"`
	WebViewBytes int64  `json:"webViewBytes"`
	BookCount    int    `json:"bookCount"`
}

type Store struct {
	mu       sync.RWMutex
	rootDir  string
	mode     string
	settings AppSettings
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

// TrimWebViewCache cleans disposable Chromium caches in LocalAppData when oversized
// and removes any legacy WebView2 folder that used to live in Roaming AppData.
func TrimWebViewCache() {
	// Clean old Roaming WebView2 folder if present
	oldWV := filepath.Join(DefaultDataDir(), "WebView2")
	if fi, err := os.Stat(oldWV); err == nil && fi.IsDir() {
		_ = os.RemoveAll(oldWV)
	}

	wvDir := WebViewCacheDir()
	total := dirSizeBytes(wvDir)
	const maxCacheBytes = 64 * 1024 * 1024
	if total <= maxCacheBytes {
		return
	}
	eb := filepath.Join(wvDir, "EBWebView")
	disposable := []string{
		filepath.Join(eb, "Crashpad"),
		filepath.Join(eb, "GPUPersistentCache"),
		filepath.Join(eb, "ShaderCache"),
		filepath.Join(eb, "component_crx_cache"),
		filepath.Join(eb, "extensions_crx_cache"),
		filepath.Join(eb, "Default", "Cache"),
		filepath.Join(eb, "Default", "Code Cache"),
		filepath.Join(eb, "Default", "GPUCache"),
	}
	for _, d := range disposable {
		_ = os.RemoveAll(d)
	}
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
	s := &Store{rootDir: rootDir, mode: mode}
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

func (s *Store) bookDirUnlocked(bookID string) string {
	return filepath.Join(s.rootDir, "books", sanitizeID(bookID))
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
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

	tmp := dst + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func copyDirRecursive(src, dst string) error {
	fi, err := os.Stat(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return copyFileSafe(src, dst)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFileSafe(path, target)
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
	wvDir := WebViewCacheDir()

	var booksBytes, sourcesBytes int64
	bookCount := 0
	if entries, err := os.ReadDir(booksDir); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			bookCount++
			bDir := filepath.Join(booksDir, ent.Name())
			_ = filepath.Walk(bDir, func(p string, info os.FileInfo, err error) error {
				if err == nil && info != nil && !info.IsDir() {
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

	return StorageInfo{
		DataDir:      root,
		ExportsDir:   exportsDir,
		PortableDir:  PortableDataDir(),
		DefaultDir:   DefaultDataDir(),
		WebViewDir:   wvDir,
		Mode:         mode,
		BooksBytes:   booksBytes,
		SourcesBytes: sourcesBytes,
		ExportsBytes: dirSizeBytes(exportsDir),
		WebViewBytes: dirSizeBytes(wvDir),
		BookCount:    bookCount,
	}
}

// MigrateDataDir copies books/, exports/, and settings.json to targetDir (safe across drives),
// updates the pointer/portable marker, removes the old copies, and switches Store live.
func (s *Store) MigrateDataDir(targetDir string, portable bool) (StorageInfo, error) {
	if portable {
		targetDir = PortableDataDir()
	}
	targetDir = strings.TrimSpace(targetDir)
	if targetDir == "" {
		return StorageInfo{}, errors.New("目标目录不能为空")
	}
	absTarget, err := filepath.Abs(filepath.Clean(targetDir))
	if err != nil {
		return StorageInfo{}, fmt.Errorf("无效目录路径: %w", err)
	}

	s.mu.Lock()
	oldRoot := s.rootDir
	if samePath(oldRoot, absTarget) {
		s.mu.Unlock()
		return s.GetStorageInfo(), nil
	}
	if isSubPath(oldRoot, absTarget) || isSubPath(absTarget, oldRoot) {
		s.mu.Unlock()
		return StorageInfo{}, errors.New("目标目录不能与当前数据目录互相嵌套")
	}

	if err := os.MkdirAll(filepath.Join(absTarget, "books"), 0o755); err != nil {
		s.mu.Unlock()
		return StorageInfo{}, fmt.Errorf("无法创建目标目录: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absTarget, "exports"), 0o755); err != nil {
		s.mu.Unlock()
		return StorageInfo{}, fmt.Errorf("无法创建导出目录: %w", err)
	}

	// Copy books/, exports/, and settings.json safely across drives
	if err := copyDirRecursive(filepath.Join(oldRoot, "books"), filepath.Join(absTarget, "books")); err != nil {
		s.mu.Unlock()
		return StorageInfo{}, fmt.Errorf("迁移书库失败: %w", err)
	}
	if err := copyDirRecursive(filepath.Join(oldRoot, "exports"), filepath.Join(absTarget, "exports")); err != nil {
		s.mu.Unlock()
		return StorageInfo{}, fmt.Errorf("迁移导出目录失败: %w", err)
	}
	oldSettings := filepath.Join(oldRoot, "settings.json")
	if _, err := os.Stat(oldSettings); err == nil {
		if err := copyFileSafe(oldSettings, filepath.Join(absTarget, "settings.json")); err != nil {
			s.mu.Unlock()
			return StorageInfo{}, fmt.Errorf("迁移配置文件失败: %w", err)
		}
	}

	// Update mode & pointer file
	pDir := PortableDataDir()
	dDir := DefaultDataDir()
	newMode := "custom"
	if pDir != "" && samePath(absTarget, pDir) {
		newMode = "portable"
		_ = os.Remove(pointerFilePath())
	} else if samePath(absTarget, dDir) {
		newMode = "default"
		_ = os.Remove(pointerFilePath())
	} else {
		_ = os.MkdirAll(dDir, 0o755)
		if err := os.WriteFile(pointerFilePath(), []byte(absTarget+"\n"), 0o644); err != nil {
			s.mu.Unlock()
			return StorageInfo{}, fmt.Errorf("写入存储路径配置失败: %w", err)
		}
	}

	// Clean old data after verified copy
	_ = os.RemoveAll(filepath.Join(oldRoot, "books"))
	_ = os.RemoveAll(filepath.Join(oldRoot, "exports"))
	if !samePath(oldRoot, dDir) {
		_ = os.Remove(filepath.Join(oldRoot, "settings.json"))
		// If leaving portable mode, remove the empty PandBooks-Data folder so next launch won't re-enter portable mode
		if pDir != "" && samePath(oldRoot, pDir) {
			_ = os.RemoveAll(oldRoot)
		}
	}

	s.rootDir = absTarget
	s.mode = newMode
	s.settings = s.loadSettings()
	s.mu.Unlock()

	return s.GetStorageInfo(), nil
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

func DefaultPresets() []ProviderPreset {
	return []ProviderPreset{
		{Key: "deepseek", Name: "DeepSeek (官方)", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat"},
		{Key: "openai", Name: "OpenAI / 通用中转", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini"},
		{Key: "gemini", Name: "Google Gemini (OpenAI 兼容)", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-2.5-flash"},
		{Key: "siliconflow", Name: "硅基流动 SiliconFlow", BaseURL: "https://api.siliconflow.cn/v1", Model: "deepseek-ai/DeepSeek-V3"},
		{Key: "dashscope", Name: "阿里通义千问 Qwen", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen-plus"},
		{Key: "ollama", Name: "Ollama 本地模型", BaseURL: "http://127.0.0.1:11434/v1", Model: "qwen2.5:14b"},
	}
}

func ensureSettingsDefaults(st *AppSettings) {
	if st.EngineMode != "cli" && st.EngineMode != "api" {
		if strings.TrimSpace(st.APIKey) != "" {
			st.EngineMode = "api"
		} else {
			st.EngineMode = "cli"
		}
	}
	if st.CLIProvider == "" {
		st.CLIProvider = "claude"
	}
	if st.Provider == "" {
		st.Provider = "deepseek"
	}
	if st.BaseURL == "" {
		st.BaseURL = "https://api.deepseek.com/v1"
	}
	if st.Model == "" {
		st.Model = "deepseek-chat"
	}
	if st.TargetLang == "" {
		st.TargetLang = "简体中文"
	}
	if st.StylePreset == "" {
		st.StylePreset = "academic"
	}
	if st.Concurrency < 1 {
		st.Concurrency = 3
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
		st.Theme = "dark"
	}
}

func (s *Store) loadSettings() AppSettings {
	p := filepath.Join(s.rootDir, "settings.json")
	st := AppSettings{MinimizeToTray: true}
	if raw, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(raw, &st)
	}
	ensureSettingsDefaults(&st)
	return st
}

func (s *Store) GetSettings() AppSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Store) SaveSettings(st AppSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ensureSettingsDefaults(&st)
	s.settings = st
	return writeJSONAtomic(filepath.Join(s.rootDir, "settings.json"), st)
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) ListBooks() ([]BookProject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	booksRoot := filepath.Join(s.rootDir, "books")
	entries, err := os.ReadDir(booksRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return []BookProject{}, nil
		}
		return nil, err
	}
	out := make([]BookProject, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		metaPath := filepath.Join(booksRoot, e.Name(), "book.json")
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var b BookProject
		if json.Unmarshal(raw, &b) == nil && b.ID != "" {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (s *Store) GetBook(bookID string) (*BookProject, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readBookUnlocked(bookID)
}

func (s *Store) readBookUnlocked(bookID string) (*BookProject, error) {
	metaPath := filepath.Join(s.bookDirUnlocked(bookID), "book.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var b BookProject
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	if b.Chapters == nil {
		b.Chapters = []ChapterSummary{}
	}
	if b.Glossary == nil {
		b.Glossary = []GlossaryEntry{}
	}
	return &b, nil
}

func (s *Store) SaveBook(b *BookProject) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b.UpdatedAt = time.Now()
	if b.Chapters == nil {
		b.Chapters = []ChapterSummary{}
	}
	if b.Glossary == nil {
		b.Glossary = []GlossaryEntry{}
	}
	return writeJSONAtomic(filepath.Join(s.bookDirUnlocked(b.ID), "book.json"), b)
}

func (s *Store) DeleteBook(bookID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.bookDirUnlocked(bookID)
	if !strings.HasPrefix(dir, filepath.Join(s.rootDir, "books")) {
		return errors.New("invalid book id")
	}
	return os.RemoveAll(dir)
}

func (s *Store) GetChapter(bookID string, chapNum int) (*Chapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readChapterUnlocked(bookID, chapNum)
}

func (s *Store) readChapterUnlocked(bookID string, chapNum int) (*Chapter, error) {
	p := filepath.Join(s.bookDirUnlocked(bookID), "chapters", fmt.Sprintf("ch-%03d.json", chapNum))
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var ch Chapter
	if err := json.Unmarshal(raw, &ch); err != nil {
		return nil, err
	}
	return &ch, nil
}

func (s *Store) SaveChapterAndRefreshStats(bookID string, ch *Chapter) (*BookProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	chPath := filepath.Join(s.bookDirUnlocked(bookID), "chapters", fmt.Sprintf("ch-%03d.json", ch.Number))
	if err := writeJSONAtomic(chPath, ch); err != nil {
		return nil, err
	}

	b, err := s.readBookUnlocked(bookID)
	if err != nil {
		return nil, err
	}

	summary := SummarizeChapter(ch)
	found := false
	for i := range b.Chapters {
		if b.Chapters[i].Number == ch.Number {
			b.Chapters[i] = summary
			found = true
			break
		}
	}
	if !found {
		b.Chapters = append(b.Chapters, summary)
		sort.Slice(b.Chapters, func(i, j int) bool {
			return b.Chapters[i].Number < b.Chapters[j].Number
		})
	}

	RecomputeBookTotals(b)
	b.UpdatedAt = time.Now()
	if err := writeJSONAtomic(filepath.Join(s.bookDirUnlocked(bookID), "book.json"), b); err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Store) SaveAllChapters(b *BookProject, chapters []Chapter) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	chapDir := filepath.Join(s.bookDirUnlocked(b.ID), "chapters")
	_ = os.RemoveAll(chapDir)
	if err := os.MkdirAll(chapDir, 0o755); err != nil {
		return err
	}

	summaries := make([]ChapterSummary, 0, len(chapters))
	for i := range chapters {
		chapters[i].Number = i + 1
		for j := range chapters[i].Blocks {
			if chapters[i].Blocks[j].ID == "" {
				chapters[i].Blocks[j].ID = fmt.Sprintf("c%d-b%d", i+1, j+1)
			}
			if chapters[i].Blocks[j].Status == "" {
				if chapters[i].Blocks[j].Type == "image" || chapters[i].Blocks[j].Type == "hr" {
					chapters[i].Blocks[j].Status = "done"
				} else {
					chapters[i].Blocks[j].Status = "pending"
				}
			}
		}
		chPath := filepath.Join(chapDir, fmt.Sprintf("ch-%03d.json", chapters[i].Number))
		if err := writeJSONAtomic(chPath, &chapters[i]); err != nil {
			return err
		}
		summaries = append(summaries, SummarizeChapter(&chapters[i]))
	}
	b.Chapters = summaries
	b.ParseStatus = "ready"
	b.ParseMessage = ""
	RecomputeBookTotals(b)
	b.UpdatedAt = time.Now()
	return writeJSONAtomic(filepath.Join(s.bookDirUnlocked(b.ID), "book.json"), b)
}

func IsTranslatableBlock(b Block) bool {
	return (b.Type == "paragraph" || b.Type == "blockquote" || b.Type == "heading") && strings.TrimSpace(b.Orig) != ""
}

func SummarizeChapter(ch *Chapter) ChapterSummary {
	sum := ChapterSummary{
		Number:    ch.Number,
		TitleOrig: ch.TitleOrig,
		TitleZh:   ch.TitleZh,
		StartPage: ch.StartPage,
		EndPage:   ch.EndPage,
	}
	for _, blk := range ch.Blocks {
		if !IsTranslatableBlock(blk) {
			continue
		}
		sum.TotalBlocks++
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

	if added == 0 {
		return b.Glossary, 0, nil
	}

	b.UpdatedAt = time.Now()
	if err := writeJSONAtomic(filepath.Join(s.bookDirUnlocked(bookID), "book.json"), b); err != nil {
		return nil, 0, err
	}
	return b.Glossary, added, nil
}
