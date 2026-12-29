package server

import (
	"errors"

	"bookpress/internal/plugins"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

// This is a local configuration check, never a claim of authentication.
func connectionInfo(st storage.AppSettings) map[string]any {
	err := translator.ValidateAutomatic(st)
	translateErr := err
	if translator.TranslationOnly(st) {
		translateErr = translator.ValidateTranslation(st)
	}
	info := map[string]any{
		"translationReady": translateErr == nil,
		"translationOnly":  translator.TranslationOnly(st),
		"configured":       err == nil,
		"missing":          errors.Is(err, translator.ErrCommandMissing),
		"channel":          plugins.ChatChannel(st),
	}
	if err != nil {
		info["reason"] = err.Error()
	}
	if translateErr != nil {
		info["translationReason"] = translateErr.Error()
	}
	return info
}
