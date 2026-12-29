// Package atomicfile publishes a file only after all writes and Close succeed.
package atomicfile

import (
	"io"
	"os"
	"path/filepath"
)

// Write keeps the temporary file beside its destination for same-volume renames.
// The caller owns the directory. A callback error always leaves dst untouched.
func Write(dst string, emit func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".pandbooks-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := emit(f); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func WriteBytes(dst string, data []byte) error {
	return Write(dst, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
