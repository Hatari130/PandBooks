package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"bookpress/internal/atomicfile"
	"bookpress/internal/brand"
	"bookpress/internal/storage"
	"bookpress/internal/translator"
)

type VocabEntry struct {
	ID           string    `json:"id"`
	Word         string    `json:"word"`
	Reading      string    `json:"reading,omitempty"` // IPA or Japanese kana/romaji
	POS          string    `json:"pos,omitempty"`     // noun / verb / idiom ...
	Meaning      string    `json:"meaning"`           // contextual Chinese meaning
	Note         string    `json:"note,omitempty"`    // nuance / usage tip
	SentenceOrig string    `json:"sentenceOrig,omitempty"`
	SentenceZh   string    `json:"sentenceZh,omitempty"`
	BookID       string    `json:"bookId,omitempty"`
	BookTitle    string    `json:"bookTitle,omitempty"`
	ChapterNum   int       `json:"chapterNum,omitempty"`
	Lang         string    `json:"lang,omitempty"`
	Mastered     bool      `json:"mastered"`
	CreatedAt    time.Time `json:"createdAt"`
}

type AddVocabRequest struct {
	Word         string `json:"word"`
	SentenceOrig string `json:"sentenceOrig,omitempty"`
	SentenceZh   string `json:"sentenceZh,omitempty"`
	BookID       string `json:"bookId,omitempty"`
	BookTitle    string `json:"bookTitle,omitempty"`
	ChapterNum   int    `json:"chapterNum,omitempty"`
	Lang         string `json:"lang,omitempty"`
	AutoLookup   bool   `json:"autoLookup"`
	Meaning      string `json:"meaning,omitempty"`
	Reading      string `json:"reading,omitempty"`
	POS          string `json:"pos,omitempty"`
	Note         string `json:"note,omitempty"`
}

type VocabStore struct {
	mu    sync.Mutex
	store *storage.Store
}

func NewVocabStore(store *storage.Store) *VocabStore {
	return &VocabStore{store: store}
}

func (v *VocabStore) dataPath() string {
	return filepath.Join(v.store.PluginDataDir(PluginVocabBook), "vocab.json")
}

func (v *VocabStore) readUnlocked() ([]VocabEntry, error) {
	raw, err := os.ReadFile(v.dataPath())
	if os.IsNotExist(err) {
		return []VocabEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []VocabEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("生词本内容不完整，已保留原文件: %w", err)
	}
	if list == nil {
		list = []VocabEntry{}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	return list, nil
}

func (v *VocabStore) writeUnlocked(list []VocabEntry) error {
	p := v.dataPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteBytes(p, data)
}

func (v *VocabStore) List(bookID string) ([]VocabEntry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	all, err := v.readUnlocked()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(bookID) == "" {
		return all, nil
	}
	out := make([]VocabEntry, 0, len(all))
	for _, it := range all {
		if it.BookID == bookID {
			out = append(out, it)
		}
	}
	return out, nil
}

func (v *VocabStore) Count() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	list, _ := v.readUnlocked()
	return len(list)
}

var reJSONObj = regexp.MustCompile(`(?s)\{.*\}`)

func (v *VocabStore) LookupAndAdd(ctx context.Context, req AddVocabRequest) (VocabEntry, error) {
	word := strings.TrimSpace(req.Word)
	if word == "" {
		return VocabEntry{}, errors.New("生词不能为空")
	}
	if len([]rune(word)) > 120 {
		word = string([]rune(word)[:120])
	}

	reading := strings.TrimSpace(req.Reading)
	pos := strings.TrimSpace(req.POS)
	meaning := strings.TrimSpace(req.Meaning)
	note := strings.TrimSpace(req.Note)

	if req.AutoLookup && meaning == "" {
		st := v.store.GetSettings()
		sys := `你是精准的双语阅读查词助手。请根据例句语境，为读者解析该外文生词/短语，严格只输出一个 JSON 对象，不要 Markdown 代码块或任何多余文字：
{"reading":"读音（日文给平假名读音，英文给简明音标 /.../）","pos":"词性（如 名词/动词/形容词/惯用语）","meaning":"结合当前例句语境的简明中文释义（15~45字）","note":"简短语境辨析或搭配提醒（可选，不超过35字）"}`

		var usr strings.Builder
		usr.WriteString(fmt.Sprintf("词条：%s\n", word))
		if req.Lang != "" {
			usr.WriteString(fmt.Sprintf("语言：%s\n", req.Lang))
		}
		if strings.TrimSpace(req.SentenceOrig) != "" {
			usr.WriteString(fmt.Sprintf("原文例句：%s\n", clipRunes(req.SentenceOrig, 400)))
		}
		if strings.TrimSpace(req.SentenceZh) != "" {
			usr.WriteString(fmt.Sprintf("中文译句：%s\n", clipRunes(req.SentenceZh, 400)))
		}

		if resp, err := translator.CallLLM(ctx, st, sys, usr.String(), nil); err == nil {
			clean := strings.TrimSpace(resp)
			if m := reJSONObj.FindString(clean); m != "" {
				var parsed struct {
					Reading string `json:"reading"`
					POS     string `json:"pos"`
					Meaning string `json:"meaning"`
					Note    string `json:"note"`
				}
				if json.Unmarshal([]byte(m), &parsed) == nil {
					reading = strings.TrimSpace(parsed.Reading)
					pos = strings.TrimSpace(parsed.POS)
					meaning = strings.TrimSpace(parsed.Meaning)
					note = strings.TrimSpace(parsed.Note)
				}
			}
			if meaning == "" {
				meaning = clipRunes(clean, 80)
			}
		} else if meaning == "" {
			meaning = "（离线收录，稍后可点 AI 查词补全释义）"
		}
	}

	if meaning == "" {
		meaning = "待补充释义"
	}

	entry := VocabEntry{
		ID:           storage.NewID("voc"),
		Word:         word,
		Reading:      reading,
		POS:          pos,
		Meaning:      meaning,
		Note:         note,
		SentenceOrig: clipRunes(req.SentenceOrig, 320),
		SentenceZh:   clipRunes(req.SentenceZh, 320),
		BookID:       req.BookID,
		BookTitle:    req.BookTitle,
		ChapterNum:   req.ChapterNum,
		Lang:         req.Lang,
		Mastered:     false,
		CreatedAt:    time.Now(),
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	list, err := v.readUnlocked()
	if err != nil {
		return VocabEntry{}, err
	}

	// Deduplicate by lowercase word + bookId (update in place if already collected)
	key := strings.ToLower(word)
	updated := false
	for i := range list {
		if strings.ToLower(list[i].Word) == key && list[i].BookID == req.BookID {
			entry.ID = list[i].ID
			entry.Mastered = list[i].Mastered
			list[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		list = append([]VocabEntry{entry}, list...)
	}
	if err := v.writeUnlocked(list); err != nil {
		return VocabEntry{}, err
	}
	return entry, nil
}

func (v *VocabStore) SetMastered(id string, mastered bool) ([]VocabEntry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	list, err := v.readUnlocked()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			list[i].Mastered = mastered
			if err := v.writeUnlocked(list); err != nil {
				return nil, err
			}
			return list, nil
		}
	}
	return nil, errors.New("未找到该生词")
}

func (v *VocabStore) Delete(id string) ([]VocabEntry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	list, err := v.readUnlocked()
	if err != nil {
		return nil, err
	}
	out := make([]VocabEntry, 0, len(list))
	for _, it := range list {
		if it.ID != id {
			out = append(out, it)
		}
	}
	if err := v.writeUnlocked(out); err != nil {
		return nil, err
	}
	return out, nil
}

func sanitizeTSV(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r\n", "<br>")
	s = strings.ReplaceAll(s, "\n", "<br>")
	return strings.TrimSpace(s)
}

func (v *VocabStore) ExportAnkiTSV(bookID string) (string, error) {
	list, err := v.List(bookID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, it := range list {
		front := it.Word
		if it.Reading != "" {
			front += "  [" + it.Reading + "]"
		}
		if it.SentenceOrig != "" {
			front += "<br><small>" + it.SentenceOrig + "</small>"
		}
		back := it.Meaning
		if it.POS != "" {
			back = "(" + it.POS + ") " + back
		}
		if it.Note != "" {
			back += "<br>" + it.Note
		}
		if it.SentenceZh != "" {
			back += "<br><small>" + it.SentenceZh + "</small>"
		}
		tag := brand.Name
		if it.Lang != "" {
			tag += " " + strings.ToUpper(it.Lang)
		}
		b.WriteString(sanitizeTSV(front))
		b.WriteByte('\t')
		b.WriteString(sanitizeTSV(back))
		b.WriteByte('\t')
		b.WriteString(tag)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func (v *VocabStore) ExportMarkdown(bookID string) (string, error) {
	list, err := v.List(bookID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# " + brand.Name + "生词本\n\n")
	for _, it := range list {
		mark := "[ ]"
		if it.Mastered {
			mark = "[x]"
		}
		header := fmt.Sprintf("- %s **%s**", mark, it.Word)
		if it.Reading != "" {
			header += fmt.Sprintf(" `%s`", it.Reading)
		}
		if it.POS != "" {
			header += fmt.Sprintf(" *%s*", it.POS)
		}
		header += fmt.Sprintf(" — %s\n", it.Meaning)
		b.WriteString(header)
		if it.Note != "" {
			b.WriteString(fmt.Sprintf("  - 辨析：%s\n", it.Note))
		}
		if it.SentenceOrig != "" {
			b.WriteString(fmt.Sprintf("  - 原句：%s\n", it.SentenceOrig))
		}
		if it.SentenceZh != "" {
			b.WriteString(fmt.Sprintf("  - 译句：%s\n", it.SentenceZh))
		}
		if it.BookTitle != "" {
			b.WriteString(fmt.Sprintf("  - 出处：《%s》第 %d 章\n", it.BookTitle, it.ChapterNum))
		}
	}
	return b.String(), nil
}
