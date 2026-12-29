package storage

import (
	"errors"
	"maps"
	"strings"
)

// The local UI sees a placeholder, never a reusable credential. A saved key
// can only be reused with the same provider, application ID and exact URL.
const SavedKeyMask = "••••••••"

type APIProfile struct {
	BaseURL      string `json:"baseUrl"`
	APIID        string `json:"apiId,omitempty"`
	APIRegion    string `json:"apiRegion,omitempty"`
	Model        string `json:"model,omitempty"`
	ProtectedKey string `json:"protectedKey,omitempty"`
	HasKey       bool   `json:"hasKey,omitempty"` // set only on a copy for the UI
}

func (st AppSettings) ForUI() AppSettings {
	if st.APIKey != "" {
		st.APIKey = SavedKeyMask
	}
	st.APIProfiles = maps.Clone(st.APIProfiles)
	for key, p := range st.APIProfiles {
		p.HasKey = p.ProtectedKey != ""
		p.ProtectedKey = ""
		st.APIProfiles[key] = p
	}
	return st
}

func (st AppSettings) savedKey(provider, endpoint, id string) (string, error) {
	if provider == st.Provider && endpoint == st.BaseURL && id == st.APIID && st.APIKey != "" {
		return st.APIKey, nil
	}
	p, ok := st.APIProfiles[provider]
	if !ok || p.BaseURL != endpoint || p.APIID != id || p.ProtectedKey == "" {
		return "", errors.New("服务、地址或应用 ID 有变动，请重新输入对应的密钥")
	}
	key, err := unprotectKey(p.ProtectedKey, provider, endpoint, id)
	if err != nil {
		return "", errors.New("当前 Windows 用户无法读取这把密钥，请重新填写")
	}
	return key, nil
}

// ResolveAPIKey is used for unsaved test translations and model discovery.
// Browser-supplied profiles are never accepted as a source of saved keys.
func (st *AppSettings) ResolveAPIKey(saved AppSettings) error {
	st.APIProfiles = nil
	if st.APIKey != SavedKeyMask {
		return nil
	}
	key, err := saved.savedKey(st.Provider, st.BaseURL, st.APIID)
	if err == nil {
		st.APIKey = key
	}
	return err
}

func (st *AppSettings) prepareProfiles(old AppSettings) error {
	if err := st.ResolveAPIKey(old); err != nil {
		return err
	}
	st.APIProfiles = maps.Clone(old.APIProfiles)
	if st.APIProfiles == nil {
		st.APIProfiles = make(map[string]APIProfile)
	}
	// When moving directly from a pre-profile version, retain its current
	// service even if the first save is a switch to another provider.
	if old.Provider != "" && old.Provider != st.Provider && old.APIKey != "" {
		if err := st.recordProfile(old, old); err != nil {
			return err
		}
	}
	return st.recordProfile(*st, old)
}

func (st *AppSettings) recordProfile(cur, old AppSettings) error {
	p := APIProfile{BaseURL: cur.BaseURL, APIID: cur.APIID, APIRegion: cur.APIRegion, Model: cur.Model}
	prev := st.APIProfiles[cur.Provider]
	unchanged := cur.Provider == old.Provider && prev.BaseURL == cur.BaseURL && prev.APIID == cur.APIID && cur.APIKey == old.APIKey
	if unchanged && prev.ProtectedKey != "" {
		// Preserve unreadable portable credentials on unrelated preference saves.
		p.ProtectedKey = prev.ProtectedKey
	} else if strings.TrimSpace(cur.APIKey) != "" {
		var err error
		p.ProtectedKey, err = protectKey(cur.APIKey, cur.Provider, cur.BaseURL, cur.APIID)
		if err != nil {
			return errors.New("Windows 无法保护翻译密钥，设置未保存")
		}
	}
	st.APIProfiles[cur.Provider] = p
	return nil
}
