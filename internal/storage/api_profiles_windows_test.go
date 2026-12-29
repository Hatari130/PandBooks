package storage

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUnusedDeepSeekAlias(t *testing.T) {
	for _, test := range []struct{ model, key, endpoint, want string }{
		{"deepseek-chat", "", "https://api.deepseek.com/v1", "deepseek-flash"},
		{"deepseek-chat", "fixture", "https://api.deepseek.com/v1", "deepseek-chat"},
		{"deepseek-chat", "", "http://127.0.0.1:1234", "deepseek-chat"},
		{"my-choice", "", "https://api.deepseek.com/v1", "my-choice"},
	} {
		st := AppSettings{EngineMode: "manual", Model: test.model, APIKey: test.key, BaseURL: test.endpoint}
		ensureSettingsDefaults(&st)
		if st.Model != test.want {
			t.Errorf("%q got %q", test.want, st.Model)
		}
	}
}

func TestAPIProfilesAreBoundToServiceAndEndpoint(t *testing.T) {
	isolatedConfig(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	const legacy = "example-legacy-key"
	const next = "example-app-secret"
	initial := AppSettings{EngineMode: "api", Provider: "custom", BaseURL: "https://example.invalid/v1", APIKey: legacy, Model: "previous-model"}
	input, _ := json.Marshal(initial)
	if err := os.WriteFile(path, input, 0600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(dir)
	get := s.GetSettings()
	if get.APIKey != legacy || get.BaseURL != initial.BaseURL || get.Model != initial.Model {
		t.Fatal("legacy connection lost")
	}
	if err := s.SaveSettings(AppSettings{EngineMode: "api", Provider: "youdao", APIKey: next, APIID: "ID-1", APISourceLang: "fr"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte(next)) || bytes.Contains(raw, []byte(legacy)) || !bytes.Contains(raw, []byte("protectedKey")) {
		t.Fatal("unprotected key on disk", err)
	}
	s = NewStore(dir)
	st := s.GetSettings()
	if st.APIKey != next || st.APISourceLang != "fr" || st.Model != "" {
		t.Fatal("failed to restore translation service")
	}
	ui := st.ForUI()
	output, _ := json.Marshal(ui)
	if ui.APIKey != SavedKeyMask || !ui.APIProfiles["custom"].HasKey || bytes.Contains(output, []byte(next)) || bytes.Contains(output, []byte("protectedKey")) {
		t.Fatal("credential escaped into browser")
	}
	// The browser does not own the profile map.
	delete(ui.APIProfiles, "custom")
	ui.EInk = true
	if err = s.SaveSettings(ui); err != nil {
		t.Fatal(err)
	}
	if s.GetSettings().APIKey != next || s.GetSettings().APIProfiles["custom"].ProtectedKey == "" {
		t.Fatal("appearance save lost a credential")
	}
	for _, mutate := range []func(*AppSettings){
		func(st *AppSettings) { st.Provider = "youdao-llm" },
		func(st *AppSettings) { st.BaseURL += "/different" },
		func(st *AppSettings) { st.APIID = "ID-2" },
	} {
		changed := ui
		mutate(&changed)
		if err := s.SaveSettings(changed); err == nil {
			t.Fatal("reused a credential out of scope")
		}
		if s.GetSettings().APIKey != next {
			t.Fatal("failed save mutated the active service")
		}
	}
	initial.APIKey = SavedKeyMask
	if err := s.SaveSettings(initial); err != nil {
		t.Fatal(err)
	}
	if NewStore(dir).GetSettings().APIKey != legacy {
		t.Fatal("previous profile lost")
	}
	// Secret is bound to its own service in DPAPI as well as in the UI.
	if _, err := unprotectKey(s.GetSettings().APIProfiles["custom"].ProtectedKey, "other", initial.BaseURL, ""); err == nil {
		t.Fatal("wrong service decrypted key")
	}
	initial.APIKey = ""
	if err := s.SaveSettings(initial); err != nil {
		t.Fatal(err)
	}
	if cleared := NewStore(dir).GetSettings(); cleared.APIKey != "" || cleared.APIProfiles["custom"].ProtectedKey != "" || cleared.APIProfiles["youdao"].ProtectedKey == "" {
		t.Fatal("clearing one key affected another")
	}
}
