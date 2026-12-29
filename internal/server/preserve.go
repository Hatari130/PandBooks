package server

import (
	"fmt"
	"strings"

	"bookpress/internal/parser"
	"bookpress/internal/storage"
)

func normBlockKey(s string) string {
	return strings.Join(strings.Fields(parser.FixBrokenLigatures(s)), " ")
}

type savedTranslation struct {
	zh, status string
	correction string
	used       bool
}

type translationQueue map[string][]*savedTranslation

func (q translationQueue) take(key string) *savedTranslation {
	for len(q[key]) > 0 {
		item := q[key][0]
		q[key] = q[key][1:]
		if !item.used {
			item.used = true
			return item
		}
	}
	return nil
}

type savedSection struct {
	title      string
	edited     bool
	correction string
	lines      translationQueue
}

// Match each occurrence at most once. Reserve same-chapter matches first, so
// a new chapter earlier in the book cannot steal another chapter's translation.
// Untranslated occurrences also occupy their position in the queue.
func (s *Server) preserveTranslations(book *storage.BookProject, chapters []storage.Chapter) (int, error) {
	if len(book.Chapters) == 0 {
		return 0, nil
	}
	sections := make(map[string][]savedSection)
	all := make(translationQueue)
	unmatched := 0
	for _, cs := range book.Chapters {
		ch, err := s.store.GetChapter(book.ID, cs.Number)
		if err != nil {
			return 0, fmt.Errorf("无法读取旧稿第 %d 章，已取消重识: %w", cs.Number, err)
		}
		section := savedSection{title: ch.TitleZh, edited: ch.TitleEdited, lines: make(translationQueue)}
		title := normBlockKey(ch.TitleOrig)
		if ch.ExtractedTitle != "" {
			title = normBlockKey(ch.ExtractedTitle)
			section.correction = ch.TitleOrig
			unmatched++
		}
		if ch.TitleZh != "" {
			unmatched++
		}
		for _, block := range ch.Blocks {
			original := block.Orig
			if block.Extracted != "" {
				original = block.Extracted
			}
			key := normBlockKey(original)
			if key == "" {
				continue
			}
			item := &savedTranslation{zh: block.Zh, status: block.Status}
			if block.Extracted != "" {
				item.correction = block.Orig
				unmatched++
			}
			if item.zh != "" {
				unmatched++
			}
			all[key] = append(all[key], item)
			section.lines[key] = append(section.lines[key], item)
		}
		sections[title] = append(sections[title], section)
	}
	apply := func(blk *storage.Block, item *savedTranslation) {
		if item == nil {
			return
		}
		if item.correction != "" {
			blk.Extracted, blk.Orig = blk.Orig, item.correction
			unmatched--
		}
		if item.zh == "" {
			return
		}
		blk.Zh, blk.Status, blk.Error = item.zh, "done", ""
		if item.status == "edited" {
			blk.Status = "edited"
		}
		unmatched--
	}
	var rest []*storage.Block
	for i := range chapters {
		ch := &chapters[i]
		title := normBlockKey(ch.TitleOrig)
		var section savedSection
		if candidates := sections[title]; len(candidates) > 0 {
			section = candidates[0]
			sections[title] = candidates[1:]
			if section.correction != "" {
				ch.ExtractedTitle, ch.TitleOrig = ch.TitleOrig, section.correction
				unmatched--
			}
			if section.title != "" {
				ch.TitleZh, ch.TitleEdited = section.title, section.edited
				unmatched--
			}
		}
		for j := range ch.Blocks {
			blk := &ch.Blocks[j]
			key := normBlockKey(blk.Orig)
			if key == "" {
				continue
			}
			if item := section.lines.take(key); item != nil {
				apply(blk, item)
			} else {
				rest = append(rest, blk)
			}
		}
	}
	for _, blk := range rest {
		apply(blk, all.take(normBlockKey(blk.Orig)))
	}
	return unmatched, nil
}

// Load the latest revision after extraction, then compare it again under the
// store lock at publication. An edit during matching results in a conflict.
func (s *Server) publishParse(original *storage.BookProject, chapters []storage.Chapter, assets string, update func(*storage.BookProject)) (*storage.BookProject, int, error) {
	book, err := s.store.GetBook(original.ID)
	if err != nil {
		return nil, 0, err
	}
	if book.ParseRevision != original.ParseRevision {
		return nil, 0, storage.ErrConflict
	}
	unmatched, err := s.preserveTranslations(book, chapters)
	if err != nil {
		return nil, 0, err
	}
	update(book)
	if err := s.store.SaveParsedBook(book, chapters, assets); err != nil {
		return nil, 0, err
	}
	return book, unmatched, nil
}
