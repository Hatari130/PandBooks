package storage

import (
	"encoding/base64"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI binds the encrypted value to this Windows user. Bind the optional
// entropy to its endpoint as well, including when settings.json is copied.
func keyBinding(provider, endpoint, id string) []byte {
	return []byte("PandBooks/translation/v1\x00" + provider + "\x00" + endpoint + "\x00" + id)
}
func protectKey(key, provider, endpoint, id string) (string, error) {
	out, err := keyData([]byte(key), keyBinding(provider, endpoint, id), true)
	return base64.StdEncoding.EncodeToString(out), err
}
func unprotectKey(key, provider, endpoint, id string) (string, error) {
	input, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return "", err
	}
	out, err := keyData(input, keyBinding(provider, endpoint, id), false)
	return string(out), err
}
func keyData(data, binding []byte, protect bool) ([]byte, error) {
	src := windows.DataBlob{Size: uint32(len(data)), Data: unsafe.SliceData(data)}
	salt := windows.DataBlob{Size: uint32(len(binding)), Data: unsafe.SliceData(binding)}
	var dst windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&src, nil, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	buf := unsafe.Slice(dst.Data, dst.Size)
	defer clear(buf)
	return append([]byte(nil), buf...), nil
}
