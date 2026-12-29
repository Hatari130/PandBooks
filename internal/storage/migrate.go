package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bookpress/internal/atomicfile"
)

var managedNames = []string{"books", "exports", "plugins", "plugins-data", "settings.json"}

// MigrateDataDir stages all managed content on the target volume before
// changing the active library. A failed copy never cleans up the source.
func (s *Store) MigrateDataDir(target string, portable bool) (StorageInfo, error) {
	if portable {
		target = PortableDataDir()
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return StorageInfo{}, errors.New("目标目录不能为空")
	}
	target, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return StorageInfo{}, fmt.Errorf("无效目录路径: %w", err)
	}
	s.mu.Lock()
	note, err := s.migrateLocked(target)
	s.mu.Unlock()
	if err != nil {
		return StorageInfo{}, err
	}
	info := s.GetStorageInfo()
	info.MigrationNote = note
	return info, nil
}

type copiedPath struct {
	rel  string
	info os.FileInfo
}

func stageLibrary(src, stage string) ([]copiedPath, error) {
	var copied []copiedPath
	for _, name := range managedNames {
		from := filepath.Join(src, name)
		ok, err := exists(from)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		err = filepath.Walk(from, func(path string, fi os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, path)
			if err != nil {
				return err
			}
			dst := filepath.Join(stage, rel)
			switch {
			case fi.IsDir():
				if err := os.MkdirAll(dst, 0o755); err != nil {
					return err
				}
			case fi.Mode().IsRegular():
				if err := copyFileSafe(path, dst); err != nil {
					return err
				}
				got, err := os.Stat(dst)
				if err != nil {
					return err
				}
				if got.Size() != fi.Size() {
					return fmt.Errorf("复制期间文件大小改变: %s", rel)
				}
			default:
				return fmt.Errorf("无法安全迁移链接或特殊文件: %s", rel)
			}
			copied = append(copied, copiedPath{rel, fi})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("迁移 %s 失败: %w", name, err)
		}
	}
	return copied, nil
}

// Only remove files actually copied, and only if their metadata is unchanged.
// Extra files arriving while the migration runs stay in the old library.
func cleanCopied(src string, items []copiedPath) error {
	var first error
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		path := filepath.Join(src, item.rel)
		cur, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err == nil && (cur.Mode() != item.info.Mode() || (!cur.IsDir() && (cur.Size() != item.info.Size() || !cur.ModTime().Equal(item.info.ModTime())))) {
			err = fmt.Errorf("文件已变化: %s", item.rel)
		}
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

func checkTarget(dir string) error {
	for _, name := range managedNames {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.IsDir() && name != "settings.json" {
			entries, err := os.ReadDir(path)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				continue
			}
		}
		return fmt.Errorf("目标位置已有 %s，未覆盖已有数据，请选择空的书库目录", name)
	}
	return nil
}

func (s *Store) migrateLocked(target string) (string, error) {
	src := s.rootDir
	if samePath(src, target) {
		return "", nil
	}
	nested := errors.New("目标目录不能与当前数据目录互相嵌套")
	if isSubPath(src, target) || isSubPath(target, src) {
		return "", nested
	}
	if len(s.recoveryErrors) > 0 {
		return "", errors.New("有书稿尚未恢复，请先处理未完成的保存再迁移")
	}
	created, err := os.Stat(target)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if created == nil {
		if err := os.MkdirAll(target, 0o755); err != nil {
			return "", err
		}
		// Remove only an empty, newly created target if migration fails.
		defer func() {
			if !samePath(s.rootDir, target) {
				_ = os.Remove(target)
			}
		}()
	}
	realSrc, err := filepath.EvalSymlinks(src)
	if err != nil {
		return "", err
	}
	realDst, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if isSubPath(realSrc, realDst) || isSubPath(realDst, realSrc) {
		return "", nested
	}
	if err := checkTarget(target); err != nil {
		return "", err
	}

	stage, err := os.MkdirTemp(target, ".pandbooks-migrate-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	copied, err := stageLibrary(src, stage)
	if err != nil {
		return "", err
	}
	if err := checkTarget(target); err != nil {
		return "", err
	}

	// A Windows directory rename cannot replace an empty directory. Keep
	// track of every item published so a pointer error can be rolled back.
	var published []string
	rollback := func(cause error) (string, error) {
		for _, name := range published {
			from := filepath.Join(target, name)
			if err := os.Rename(from, filepath.Join(stage, name)); err != nil {
				cause = errors.Join(cause, err)
			}
		}
		return "", cause
	}
	for _, name := range managedNames {
		from, dst := filepath.Join(stage, name), filepath.Join(target, name)
		ok, err := exists(from)
		if err != nil {
			return rollback(err)
		}
		if !ok {
			continue
		}
		if fi, err := os.Lstat(dst); err == nil {
			if !fi.IsDir() {
				return rollback(fmt.Errorf("目标文件已存在: %s", name))
			}
			if err := os.Remove(dst); err != nil {
				return rollback(err)
			}
		} else if !os.IsNotExist(err) {
			return rollback(err)
		}
		if err := os.Rename(from, dst); err != nil {
			return rollback(err)
		}
		published = append(published, name)
	}

	portable := PortableDataDir()
	mode := "custom"
	if portable != "" && samePath(target, portable) {
		mode = "portable"
	} else if samePath(target, DefaultDataDir()) {
		mode = "default"
	}
	// Portable mode is selected by directory existence at startup. Detach
	// that directory by rename, never recursively delete an entire user root.
	old := src
	if portable != "" && samePath(src, portable) {
		old = src + "-" + NewID("migrated")
		if err := os.Rename(src, old); err != nil {
			return rollback(err)
		}
	}
	if mode == "custom" {
		if err = os.MkdirAll(DefaultDataDir(), 0o755); err == nil {
			err = atomicfile.WriteBytes(pointerFilePath(), []byte(target+"\n"))
		}
	} else {
		err = os.Remove(pointerFilePath())
		if os.IsNotExist(err) {
			err = nil
		}
	}
	if err != nil {
		if old != src {
			err = errors.Join(err, os.Rename(old, src))
		}
		return rollback(fmt.Errorf("保存书库位置失败: %w", err))
	}

	s.rootDir, s.mode = target, mode
	clear(s.versions)
	if err := cleanCopied(old, copied); err != nil {
		return fmt.Sprintf("迁移已完成，部分源文件保留在 %s（%v）", old, err), nil
	}
	if old != src {
		if err := os.Remove(old); err != nil {
			return "迁移已完成，额外文件保留在 " + old, nil
		}
	}
	return "", nil
}
