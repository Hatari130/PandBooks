package plugins

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"bookpress/internal/brand"
	"bookpress/internal/storage"
)

const (
	PluginAIAssistant    = "ai-assistant"
	PluginVocabBook      = "vocab-notebook"
	PluginZLibrary       = "z-library"
	PluginFilmTerms      = "film-terms"
	PluginReadingPrompts = "reading-prompts"
)

type Manifest struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Version         string   `json:"version"`
	Author          string   `json:"author,omitempty"`
	Installed       bool     `json:"installed"`
	Managed         bool     `json:"managed"`
	HasData         bool     `json:"hasData,omitempty"`
	NeedsRepair     bool     `json:"needsRepair,omitempty"`
	UpdateAvailable bool     `json:"updateAvailable,omitempty"`
	Requires        string   `json:"requires,omitempty"`
	Bytes           int64    `json:"bytes,omitempty"`
	SHA256          string   `json:"sha256,omitempty"`
	Enabled         bool     `json:"enabled"`
	Capabilities    []string `json:"capabilities"` // "drawer" | "selection" | "exporter" | "postprocess" | "pack"
	Dir             string   `json:"dir,omitempty"`
}

type Manager struct {
	mutations sync.Mutex
	transport http.RoundTripper
	store     *storage.Store
	Vocab     *VocabStore
	Chat      *AssistantStore
}

func NewManager(store *storage.Store) *Manager {
	return &Manager{
		store: store,
		Vocab: NewVocabStore(store),
		Chat:  NewAssistantStore(store),
	}
}

func (m *Manager) disabledSet() map[string]bool {
	st := m.store.GetSettings()
	set := make(map[string]bool, len(st.DisabledPlugins))
	for _, id := range st.DisabledPlugins {
		set[strings.TrimSpace(id)] = true
	}
	return set
}

func (m *Manager) IsEnabled(id string) bool {
	if m.disabledSet()[id] {
		return false
	}
	_, ok := m.verified(id)
	return ok
}

func (m *Manager) List() []Manifest {
	return m.items(false)
}

func (m *Manager) Catalog() []Manifest {
	return m.items(true)
}

func (m *Manager) items(includeCatalog bool) []Manifest {
	disabled := m.disabledSet()
	seen := map[string]bool{}
	out := make([]Manifest, 0, len(releases))
	for _, pkg := range releases {
		seen[pkg.ID] = true
		_, installed := m.verified(pkg.ID)
		present := installed || m.fileExists(pkg.ID)
		if !present && !includeCatalog {
			continue
		}
		upgrade := present && !installed && m.canUpdate(pkg.ID)
		out = append(out, Manifest{ID: pkg.ID, Name: pkg.Name, Version: pkg.Version, Description: pkg.Description,
			Managed: true, Author: brand.Name, Bytes: pkg.Bytes, SHA256: pkg.SHA256, Requires: pkg.Requires,
			Installed: present, UpdateAvailable: upgrade, NeedsRepair: present && !installed && !upgrade, Enabled: installed && !disabled[pkg.ID],
			HasData: m.hasData(pkg.ID)})
	}

	// Scan external plugins in <dataDir>/plugins/<id>/plugin.json
	pluginsDir := m.store.PluginsDir()
	entries, err := os.ReadDir(pluginsDir)
	if err == nil {
		var ext []Manifest
		for _, ent := range entries {
			if !ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
				continue
			}
			mPath := filepath.Join(pluginsDir, ent.Name(), "plugin.json")
			raw, err := readRegular(mPath, 64<<10)
			if err != nil {
				continue
			}
			var mf Manifest
			if json.Unmarshal(raw, &mf) != nil {
				continue
			}
			if strings.TrimSpace(mf.ID) == "" {
				mf.ID = ent.Name()
			}
			if seen[mf.ID] || !validLocalID.MatchString(mf.ID) {
				continue
			}
			if strings.TrimSpace(mf.Name) == "" {
				mf.Name = mf.ID
			}
			if strings.TrimSpace(mf.Version) == "" {
				mf.Version = "0.1.0"
			}
			// Local manifests are descriptive only. They cannot claim a verified
			// runtime, a managed uninstall path or a download URL.
			mf = Manifest{ID: mf.ID, Name: mf.Name, Version: mf.Version, Author: mf.Author, Description: mf.Description,
				Capabilities: mf.Capabilities, Installed: true}
			mf.Dir = filepath.Join(pluginsDir, ent.Name())
			mf.Enabled = !disabled[mf.ID]
			seen[mf.ID] = true
			ext = append(ext, mf)
		}
		sort.Slice(ext, func(i, j int) bool { return ext[i].ID < ext[j].ID })
		out = append(out, ext...)
	}

	return out
}

func (m *Manager) SetEnabled(id string, enabled bool) ([]Manifest, error) {
	id = strings.TrimSpace(id)
	m.mutations.Lock()
	defer m.mutations.Unlock()
	found := false
	for _, p := range m.List() {
		if p.ID == id && !p.NeedsRepair {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("请先安装插件")
	}
	if err := m.saveEnabled(id, enabled); err != nil {
		return nil, err
	}
	return m.Catalog(), nil
}

func (m *Manager) saveEnabled(id string, enabled bool) error {
	return m.store.UpdateSettings(func(st *storage.AppSettings) {
		next := make([]string, 0, len(st.DisabledPlugins)+1)
		for _, x := range st.DisabledPlugins {
			if strings.TrimSpace(x) != "" && strings.TrimSpace(x) != id {
				next = append(next, strings.TrimSpace(x))
			}
		}
		if !enabled {
			next = append(next, id)
		}
		st.DisabledPlugins = next
	})
}
