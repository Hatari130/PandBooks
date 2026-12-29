package plugins

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"bookpress/internal/storage"
)

func TestExplicitPluginUpdate(t *testing.T) {
	for _, id := range []string{PluginAIAssistant, PluginZLibrary} {
		t.Run(id, func(t *testing.T) {
			st := storage.NewStore(t.TempDir())
			m := NewManager(st)
			path := filepath.Join(st.PluginsDir(), id+".pbpack")
			p, _ := approved(id)
			old := []byte("approved earlier build of " + id)
			prev := priorModules[id]
			priorModules[id] = release{Bytes: int64(len(old)), SHA256: fmt.Sprintf("%x", sha256.Sum256(old))}
			defer func() { priorModules[id] = prev }()
			if err := os.WriteFile(path, old, 0600); err != nil {
				t.Fatal(err)
			}
			if !m.canUpdate(id) || m.IsEnabled(id) {
				t.Fatal("old runtime should only be eligible for update")
			}
			for _, p := range m.Catalog() {
				if p.ID == id && (!p.Installed || p.Enabled || p.NeedsRepair || !p.UpdateAvailable) {
					t.Fatalf("invalid update state %+v", p)
				}
			}
			if err := m.saveEnabled(id, false); err != nil {
				t.Fatal(err)
			}
			for _, bad := range []bool{true, false} {
				m.SetDownloadTransport(roundTrip(func(*http.Request) (*http.Response, error) {
					if bad {
						return testResponse([]byte("invalid")), nil
					}
					return nil, os.ErrPermission
				}))
				if err := m.Install(t.Context(), id); err == nil {
					t.Fatal("unexpected update")
				}
				if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, old) {
					t.Fatal("old package changed on failure")
				}
			}
			m.SetDownloadTransport(roundTrip(func(*http.Request) (*http.Response, error) { return testResponse(packageFixture(t, p)), nil }))
			if err := m.Install(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			if _, ok := m.verified(id); !ok || m.canUpdate(id) || m.IsEnabled(id) {
				t.Fatal("update must keep a disabled package disabled")
			}
			if _, err := m.SetEnabled(id, true); err != nil || !m.IsEnabled(id) {
				t.Fatal("new package not usable", err)
			}
		})
	}
}
