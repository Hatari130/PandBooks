package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrConflict signals that data has changed since a slow operation started.
var ErrConflict = errors.New("书稿已更改，请刷新后重试")

func chapterPath(num int) string {
	if num == 0 {
		return "chapters"
	}
	return filepath.Join("chapters", fmt.Sprintf("ch-%03d.json", num))
}

// Snapshot reads matching book metadata and chapter contents without interleaving
// any batch commits. The returned values are owned by the caller.
func (s *Store) Snapshot(id string) (*BookProject, []Chapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	book, err := s.readBookUnlocked(id)
	if err != nil {
		return nil, nil, err
	}
	chapters := make([]Chapter, len(book.Chapters))
	for i, sum := range book.Chapters {
		if sum.Number != i+1 {
			return nil, nil, fmt.Errorf("书稿目录缺少第 %d 章", i+1)
		}
		ch, err := s.readChapterUnlocked(id, sum.Number)
		if err != nil {
			return nil, nil, fmt.Errorf("读取第 %d 章失败: %w", sum.Number, err)
		}
		chapters[i] = *ch
	}
	return book, chapters, nil
}

// ChapterSnapshot reads the translation context and its source text together.
// A reparse cannot replace the chapter between these two reads.
func (s *Store) ChapterSnapshot(id string, num int) (*BookProject, *Chapter, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	book, err := s.readBookUnlocked(id)
	if err != nil {
		return nil, nil, err
	}
	if num < 1 || num > len(book.Chapters) || book.Chapters[num-1].Number != num {
		return nil, nil, fmt.Errorf("第 %d 章不存在: %w", num, os.ErrNotExist)
	}
	ch, err := s.readChapterUnlocked(id, num)
	return book, ch, err
}

// UpdateChapter commits against the latest chapter and book, under the same lock
// as manual edits. No network or nested Store calls are allowed in edit.
func (s *Store) UpdateChapter(id string, num int, edit func(*Chapter, *BookProject) error) (*BookProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	book, err := s.readBookUnlocked(id)
	if err != nil {
		return nil, err
	}
	if num < 1 || num > len(book.Chapters) || book.Chapters[num-1].Number != num {
		return nil, fmt.Errorf("第 %d 章不存在: %w", num, os.ErrNotExist)
	}
	ch, err := s.readChapterUnlocked(id, num)
	if err != nil {
		return nil, err
	}
	if err := edit(ch, book); err != nil {
		return nil, err
	}
	if ch.Number != num || book.ID != id {
		return nil, ErrConflict
	}

	prepareBook(book)
	summary := SummarizeChapter(ch)
	summary.Revision = book.UpdatedAt.Format(time.RFC3339Nano)
	book.Chapters[num-1] = summary
	RecomputeBookTotals(book)
	if err := s.commitChapters(book, num, []Chapter{*ch}, "", false); err != nil {
		return nil, err
	}
	return book, nil
}

func (s *Store) SaveAllChapters(b *BookProject, chapters []Chapter) error {
	return s.SaveParsedBook(b, chapters, "")
}

// SaveParsedBook replaces a complete parse. A stale parse cannot overwrite
// edits made during parsing or recreate a deleted project. Assets, when given,
// are consumed from a temporary directory on the same volume.
func (s *Store) SaveParsedBook(b *BookProject, chapters []Chapter, assets string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(chapters) == 0 {
		return errors.New("没有可保存的章节")
	}
	old, err := s.readBookUnlocked(b.ID)
	switch {
	case err == nil:
		if !old.UpdatedAt.Equal(b.UpdatedAt) || old.ParseRevision != b.ParseRevision {
			return ErrConflict
		}
	case !os.IsNotExist(err) || len(b.Chapters) > 0 || b.ParseRevision != "" || b.ParseStatus != "":
		return err
	}
	next := *b
	next.ParseRevision = NewID("parse")
	next.Chapters = make([]ChapterSummary, len(chapters))
	prepareBook(&next)
	for i := range chapters {
		ch := &chapters[i]
		ch.Number = i + 1
		seen := make(map[string]bool, len(ch.Blocks))
		for j := range ch.Blocks {
			blk := &ch.Blocks[j]
			if blk.ID == "" {
				blk.ID = fmt.Sprintf("c%d-b%d", i+1, j+1)
			}
			if seen[blk.ID] {
				return fmt.Errorf("第 %d 章有重复段落编号 %q", i+1, blk.ID)
			}
			seen[blk.ID] = true
			if blk.Status == "" {
				blk.Status = "pending"
				if blk.Type == "image" || blk.Type == "hr" {
					blk.Status = "done"
				}
			}
		}
		next.Chapters[i] = SummarizeChapter(ch)
		next.Chapters[i].Revision = next.ParseRevision
	}
	next.ParseStatus, next.ParseMessage = "ready", ""
	RecomputeBookTotals(&next)
	if err := s.commitChapters(&next, 0, chapters, assets, old != nil && len(old.Chapters) > 0); err != nil {
		return err
	}
	*b = next
	return nil
}

const (
	pendingDir = ".pandbooks-pending"
	backupDir  = "previous-parse"
)

// The journal only contains flags, never paths supplied by a document.
// A staged book.json is the rollback marker. Renaming it onto live book.json
// commits the transaction after every chapter and asset is in place.
type changeSet struct {
	Chapter               int
	Cover, Images, Backup bool
}

func (c changeSet) paths() []string {
	names := []string{chapterPath(c.Chapter)}
	if c.Cover {
		names = append(names, "cover.img")
	}
	if c.Images {
		names = append(names, "imgs")
	}
	return names
}

func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func moveIfPresent(src, dst string) (bool, error) {
	ok, err := exists(src)
	if !ok || err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	if err := os.Rename(src, dst); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) commitChapters(book *BookProject, num int, chapters []Chapter, assets string, backup bool) error {
	dir := s.bookDirUnlocked(book.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if ok, err := exists(filepath.Join(dir, pendingDir)); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("存在尚未处理的书稿事务: %w", os.ErrExist)
	}
	if backup {
		prev := filepath.Join(dir, backupDir)
		if ok, err := exists(prev); err != nil {
			return err
		} else if ok {
			raw, err := os.ReadFile(filepath.Join(prev, "book.json"))
			var previous BookProject
			if err != nil || json.Unmarshal(raw, &previous) != nil || previous.ID != book.ID {
				return fmt.Errorf("备份目录 %s 已被占用，未覆盖原文件", prev)
			}
		}
	}
	stage, err := os.MkdirTemp(dir, ".pandbooks-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "next")
	for i := range chapters {
		if err := writeJSONAtomic(filepath.Join(next, chapterPath(chapters[i].Number)), &chapters[i]); err != nil {
			return err
		}
	}
	if err := writeJSONAtomic(filepath.Join(next, "book.json"), book); err != nil {
		return err
	}
	plan := changeSet{Chapter: num, Backup: backup}
	if assets != "" {
		info, err := os.Stat(assets)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("解析资源路径不是目录")
		}
		plan.Cover, err = moveIfPresent(filepath.Join(assets, "cover.img"), filepath.Join(next, "cover.img"))
		if err != nil {
			return err
		}
		plan.Images, err = moveIfPresent(filepath.Join(assets, "imgs"), filepath.Join(next, "imgs"))
		if err != nil {
			return err
		}
	}
	if backup {
		if err := copyFileSafe(filepath.Join(dir, "book.json"), filepath.Join(stage, "old", "book.json")); err != nil {
			return err
		}
	}
	if err := writeJSONAtomic(filepath.Join(stage, "change.json"), plan); err != nil {
		return err
	}
	if err := os.Rename(stage, filepath.Join(dir, pendingDir)); err != nil {
		return err
	}

	commitErr := plan.install(dir)
	if commitErr == nil {
		s.versions[book.ID] = book.UpdatedAt.Format(time.RFC3339Nano)
	}
	if err := plan.finish(dir); err != nil {
		// Never read a partially rolled-back pair or start another transaction
		// over the journal. On next launch recovery can safely be retried.
		delete(s.versions, book.ID)
		s.recoveryErrors[book.ID] = fmt.Errorf("书稿事务未清理，请关闭占用文件的程序后重启: %w", err)
		return errors.Join(commitErr, s.recoveryErrors[book.ID])
	}
	return commitErr
}

func (c changeSet) install(dir string) error {
	pending := filepath.Join(dir, pendingDir)
	for _, name := range c.paths() {
		live := filepath.Join(dir, name)
		if _, err := moveIfPresent(live, filepath.Join(pending, "old", name)); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(pending, "next", name), live); err != nil {
			return err
		}
	}
	return os.Rename(filepath.Join(pending, "next", "book.json"), filepath.Join(dir, "book.json"))
}

// finish is idempotent, including when interrupted during rollback or backup rotation.
func (c changeSet) finish(dir string) error {
	pending := filepath.Join(dir, pendingDir)
	rollback, err := exists(filepath.Join(pending, "next", "book.json"))
	if err != nil {
		return err
	}
	if rollback {
		for _, name := range c.paths() {
			live, staged := filepath.Join(dir, name), filepath.Join(pending, "next", name)
			if ok, err := exists(staged); err != nil {
				return err
			} else if !ok {
				if err := os.Rename(live, staged); err != nil {
					return err
				}
			}
			if _, err := moveIfPresent(filepath.Join(pending, "old", name), live); err != nil {
				return err
			}
		}
	} else if c.Backup {
		old := filepath.Join(pending, "old")
		if ok, err := exists(old); err != nil {
			return err
		} else if ok {
			previous := filepath.Join(dir, backupDir)
			if _, err := moveIfPresent(previous, filepath.Join(pending, "expired")); err != nil {
				return err
			}
			if err := os.Rename(old, previous); err != nil {
				return err
			}
		}
	}
	// Detach before cleanup so a partially removed journal is never replayed.
	retired := filepath.Join(dir, "."+NewID("pandbooks-retired"))
	if err := os.Rename(pending, retired); err != nil {
		return err
	}
	_ = os.RemoveAll(retired)
	return nil
}

func (s *Store) recoverPending() {
	root := filepath.Join(s.rootDir, "books")
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		path := filepath.Join(dir, pendingDir)
		ok, err := exists(path)
		if !ok && err == nil {
			continue
		}
		if err == nil {
			var raw []byte
			raw, err = os.ReadFile(filepath.Join(path, "change.json"))
			var plan changeSet
			if err == nil {
				err = json.Unmarshal(raw, &plan)
			}
			if err == nil && plan.Chapter < 0 {
				err = errors.New("无效的章节编号")
			}
			if err == nil {
				err = plan.finish(dir)
			}
		}
		if err != nil {
			s.recoveryErrors[entry.Name()] = fmt.Errorf("恢复未完成的书稿保存失败: %w", err)
		}
	}
}
