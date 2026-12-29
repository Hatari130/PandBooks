package plugins

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"bookpress/internal/atomicfile"
)

// The local executable contains only the approved catalog and digests.
// No remote manifest, script argument or local plugin.json can expand it.
//
//go:embed index.json
var catalogJSON []byte

// Immutable revision of Hatari130/PandBooks (pandbooks-plugins), paired with
// the embedded catalog. Later releases on the branch cannot change this build.
const releaseRef = "eb82541fb50ecf7158a40e51ea0d1b6f387d8d68"
const maxPackageBytes = 512 << 10

var (
	validLocalID  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	errPluginBusy = errors.New("有插件正在变更，请稍后再试")
	errDigest     = errors.New("插件包与阅读器核准的版本不一致，未安装")
	releases      = trustedEntries()
)

type release struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	File        string `json:"file"`
	Requires    string `json:"requires"`
	Bytes       int64  `json:"bytes"`
	SHA256      string `json:"sha256"`
}

func trustedEntries() []release {
	var index struct {
		Schema  int       `json:"schema"`
		Plugins []release `json:"plugins"`
	}
	if err := json.Unmarshal(catalogJSON, &index); err != nil || index.Schema != 1 {
		panic("invalid compiled plugin catalog")
	}
	seen := map[string]bool{}
	for _, p := range index.Plugins {
		if seen[p.ID] || !validLocalID.MatchString(p.ID) || p.Bytes <= 0 || p.Bytes > maxPackageBytes || len(p.SHA256) != 64 ||
			!filepath.IsLocal(p.File) || filepath.Base(p.File) != p.File || strings.ContainsAny(p.File, "?#%") {
			panic("invalid approved plugin entry")
		}
		seen[p.ID] = true
	}
	return index.Plugins
}
func approved(id string) (release, bool) {
	for _, p := range releases {
		if p.ID == id {
			return p, true
		}
	}
	return release{}, false
}

func (p release) matches(data []byte) bool {
	if int64(len(data)) != p.Bytes {
		return false
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]) == p.SHA256
}

func readRegular(path string, limit int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, errDigest
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		return nil, errDigest
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, errDigest
	}
	return data, err
}

// Keep installed packages separate from both user-created plugin folders
// and persistent records. The only removable object is one reserved file.
func (m *Manager) location(id string) (string, error) {
	if _, ok := approved(id); !ok {
		return "", errors.New("插件不在发布目录中")
	}
	dir := m.store.PluginsDir()
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return "", errors.New("插件目录不可用，请检查书库位置")
	}
	return filepath.Join(dir, id+".pbpack"), nil
}
func (m *Manager) fileExists(id string) bool {
	path, err := m.location(id)
	if err != nil {
		return false
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular()
}

// Only the exact previous modules may be replaced on an explicit update.
// They are never served by the current runtime or treated as enabled.
var priorModules = map[string]release{
	"ai-assistant": {Bytes: 21738, SHA256: "e501173df6eb1377671c5776a1f424d000610c5f9d4ee7e5c5c0d1aff305e075"},
	"z-library":    {Bytes: 44334, SHA256: "99c70c3f54e49f19183f9b18e8c1c1ad009bad9933f753faccd7c104321733f5"},
}

func isPriorModule(id, path string) bool {
	prev, ok := priorModules[id]
	if !ok {
		return false
	}
	data, err := readRegular(path, prev.Bytes)
	return err == nil && prev.matches(data)
}

func (m *Manager) canUpdate(id string) bool {
	path, err := m.location(id)
	return err == nil && isPriorModule(id, path)
}
func (m *Manager) verified(id string) ([]byte, bool) {
	p, ok := approved(id)
	if !ok {
		return nil, false
	}
	path, err := m.location(id)
	if err != nil {
		return nil, false
	}
	raw, err := readRegular(path, p.Bytes)
	if err != nil || !p.matches(raw) {
		return nil, false
	}
	return raw, true
}
func (m *Manager) hasData(id string) bool {
	if id != PluginAIAssistant && id != PluginVocabBook {
		return false
	}
	files, _ := os.ReadDir(filepath.Join(m.store.RootDir(), "plugins-data", id))
	for _, f := range files {
		if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".json") {
			return true
		}
	}
	return false
}

func (m *Manager) packageBytes(id string) ([]byte, bool) {
	if m.disabledSet()[id] {
		return nil, false
	}
	return m.verified(id)
}

func (m *Manager) Module(id, digest string) ([]byte, bool) {
	p, ok := approved(id)
	if !ok || (id != PluginAIAssistant && id != PluginVocabBook && id != PluginZLibrary) || p.SHA256 != digest {
		return nil, false
	}
	return m.packageBytes(id)
}

type Prompt struct {
	Label    string `json:"label"`
	Question string `json:"question"`
}

func (m *Manager) Prompts() []Prompt {
	if !m.IsEnabled(PluginAIAssistant) {
		return nil
	}
	var prompts []Prompt
	if raw, ok := m.packageBytes(PluginReadingPrompts); ok {
		_ = json.Unmarshal(raw, &prompts)
	}
	return prompts
}
func (m *Manager) LookupAndAdd(ctx context.Context, req AddVocabRequest) (VocabEntry, error) {
	if !m.IsEnabled(PluginVocabBook) {
		return VocabEntry{}, errors.New("生词本未启用")
	}
	if raw, ok := m.packageBytes(PluginFilmTerms); ok && strings.TrimSpace(req.Meaning) == "" {
		var terms map[string]string
		if json.Unmarshal(raw, &terms) == nil {
			word := strings.ToLower(strings.Join(strings.Fields(req.Word), " "))
			if meaning := terms[word]; meaning != "" {
				req.Meaning = meaning
				req.Note = "电影术语 · 离线词库"
			}
		}
	}
	if m.store.GetSettings().EngineMode == "off" {
		req.AutoLookup = false
	}
	return m.Vocab.LookupAndAdd(ctx, req)
}

// The transport is injected only by Go tests. End users cannot set URLs,
// request headers, local paths or expected digests from the WebView.
func (m *Manager) SetDownloadTransport(tr http.RoundTripper) { m.transport = tr }

func (m *Manager) download(ctx context.Context, p release) ([]byte, error) {
	client := &http.Client{Transport: m.transport, Timeout: 16 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	// Only these two public GitHub endpoints can serve a pinned package.
	links := []string{
		"https://raw.githubusercontent.com/Hatari130/PandBooks/" + releaseRef + "/v1/" + p.File,
		"https://api.github.com/repos/Hatari130/PandBooks/contents/v1/" + p.File + "?ref=" + releaseRef,
	}
	ctx, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()
	for i, link := range links {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "PandBooks-Plugins/1")
		req.Header.Set("Cache-Control", "no-cache")
		if i == 1 {
			req.Header.Set("Accept", "application/vnd.github.raw+json")
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, p.Bytes+1))
		resp.Body.Close()
		if err != nil {
			continue
		}
		if !p.matches(raw) {
			return nil, errDigest
		}
		return raw, nil
	}
	return nil, errors.New("无法从 GitHub 获取插件，请检查网络后重试。已有插件和记录不受影响。")
}

func (m *Manager) Install(ctx context.Context, id string) error {
	if !m.mutations.TryLock() {
		return errPluginBusy
	}
	defer m.mutations.Unlock()
	path, err := m.location(id)
	if err != nil {
		return err
	}
	if data, ok := m.verified(id); ok && len(data) > 0 {
		return nil
	}
	updating := isPriorModule(id, path)
	if _, err = os.Lstat(path); err == nil {
		if !updating {
			return errors.New("本机已有不匹配的插件文件，请检查插件目录后重试")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	p, _ := approved(id)
	data, err := m.download(ctx, p)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	current, err := m.location(id)
	if err != nil || current != path {
		return errors.New("插件目录已改变，请重试")
	}
	if updating {
		if !isPriorModule(id, path) {
			return errors.New("插件文件已变化，请重新检查")
		}
	} else if _, err = os.Lstat(path); !os.IsNotExist(err) {
		return errors.New("插件文件已变化，请重新检查")
	}
	if err := atomicfile.WriteBytes(path, data); err != nil {
		return fmt.Errorf("无法保存插件：%w", err)
	}
	if !updating && m.disabledSet()[id] {
		if err := m.saveEnabled(id, true); err != nil {
			return fmt.Errorf("已安装，请手动启用：%w", err)
		}
	}
	return nil
}

func (m *Manager) Uninstall(id string) error {
	if !m.mutations.TryLock() {
		return errPluginBusy
	}
	defer m.mutations.Unlock()
	path, err := m.location(id)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("无法移除链接或目录，请检查插件位置")
	}
	// The requested action removes the installation only. User data is never
	// located beneath 'plugins' and is not touched here, even on repair.
	if err := os.Remove(path); err != nil {
		return err
	}
	if m.disabledSet()[id] {
		return m.saveEnabled(id, true)
	}
	return nil
}
