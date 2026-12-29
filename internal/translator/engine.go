package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"bookpress/internal/brand"
	"bookpress/internal/storage"
)

type JobStatus struct {
	Running        bool              `json:"running"`
	BookID         string            `json:"bookId"`
	BookTitle      string            `json:"bookTitle"`
	Scope          string            `json:"scope"` // "book" | "chapter"
	ChapterNum     int               `json:"chapterNum"`
	TotalJobs      int               `json:"totalJobs"`
	DoneJobs       int               `json:"doneJobs"`
	SkippedJobs    int               `json:"skippedJobs"`
	TitleErrors    int               `json:"titleErrors"`
	ErrorJobs      int               `json:"errorJobs"`
	TotalBatches   int               `json:"totalBatches"`
	DoneBatches    int               `json:"doneBatches"`
	ActiveBatches  int               `json:"activeBatches"`
	ActiveBlockIDs []string          `json:"activeBlockIds,omitempty"`
	LiveDrafts     map[string]string `json:"liveDrafts,omitempty"`
	Message        string            `json:"message"`
	LastError      string            `json:"lastError,omitempty"`
	StartedAt      time.Time         `json:"startedAt,omitempty"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

type TrayNotifyFunc func(running bool, tooltip string)

type Engine struct {
	store        *storage.Store
	mu           sync.Mutex
	jobDone      chan struct{}
	cancelFunc   context.CancelFunc
	status       JobStatus
	activeBlocks map[string]int
	liveDrafts   map[string]string
	onTray       TrayNotifyFunc
}

func NewEngine(store *storage.Store, onTray TrayNotifyFunc) *Engine {
	return &Engine{
		store:        store,
		onTray:       onTray,
		activeBlocks: make(map[string]int),
		liveDrafts:   make(map[string]string),
		status:       JobStatus{UpdatedAt: time.Now()},
	}
}

func (e *Engine) SetTrayCallback(fn TrayNotifyFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onTray = fn
}

func (e *Engine) GetStatus() JobStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	snap := e.status
	if len(e.activeBlocks) > 0 {
		ids := make([]string, 0, len(e.activeBlocks))
		for id := range e.activeBlocks {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		snap.ActiveBlockIDs = ids
	}
	if len(e.liveDrafts) > 0 {
		drafts := make(map[string]string, len(e.liveDrafts))
		for k, v := range e.liveDrafts {
			drafts[k] = v
		}
		snap.LiveDrafts = drafts
	}
	return snap
}

func (e *Engine) markBatchStart(blockIDs []string, chapNum int) {
	e.mu.Lock()
	for _, id := range blockIDs {
		e.activeBlocks[id] = chapNum
	}
	e.status.ActiveBatches++
	if e.status.ChapterNum == 0 || chapNum < e.status.ChapterNum {
		e.status.ChapterNum = chapNum
	}
	e.status.Message = fmt.Sprintf("正在译制第 %d 章 · %d 批并发 · 已完 %d / %d 段",
		chapNum, e.status.ActiveBatches, e.status.DoneJobs, e.status.TotalJobs)
	e.status.UpdatedAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) updateLiveDraft(blockID, text string) {
	if blockID == "" || strings.TrimSpace(text) == "" {
		return
	}
	e.mu.Lock()
	if _, active := e.activeBlocks[blockID]; active {
		e.liveDrafts[blockID] = text
		e.status.UpdatedAt = time.Now()
	}
	e.mu.Unlock()
}

func (e *Engine) markBatchEnd(blockIDs []string) {
	e.mu.Lock()
	for _, id := range blockIDs {
		delete(e.activeBlocks, id)
		delete(e.liveDrafts, id)
	}
	if e.status.ActiveBatches > 0 {
		e.status.ActiveBatches--
	}
	e.status.UpdatedAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) IsRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status.Running
}

func (e *Engine) Stop() {
	e.mu.Lock()
	cancel := e.cancelFunc
	if e.status.Running {
		e.status.Message = "正在暂停，等待当前写入完成…"
		e.status.UpdatedAt = time.Now()
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// StopBook waits for writes already dispatched by this job before a reparse
// or deletion. A different book's translation is left alone.
func (e *Engine) StopBook(ctx context.Context, id string) error {
	e.mu.Lock()
	if !e.status.Running || (id != "" && e.status.BookID != id) {
		e.mu.Unlock()
		return nil
	}
	cancel, done := e.cancelFunc, e.jobDone
	e.mu.Unlock()
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (e *Engine) updateStatus(mut func(st *JobStatus)) {
	e.mu.Lock()
	mut(&e.status)
	e.status.UpdatedAt = time.Now()
	snap := e.status
	cb := e.onTray
	e.mu.Unlock()

	if cb != nil {
		tip := brand.Name + " · 空闲"
		if snap.Running {
			pct := 0
			if snap.TotalJobs > 0 {
				pct = (snap.DoneJobs * 100) / snap.TotalJobs
			}
			tip = fmt.Sprintf("译制中 (%d%%) · %s", pct, snap.BookTitle)
		}
		cb(snap.Running, tip)
	}
}

func (e *Engine) StartTranslate(bookID string, chapterNum int, forceRetranslate bool) error {
	return e.StartTranslateAtRevision(bookID, chapterNum, forceRetranslate, nil)
}

func (e *Engine) StartTranslateAtRevision(bookID string, chapterNum int, forceRetranslate bool, parseRevision *string) error {
	return e.StartJob(bookID, chapterNum, JobOptions{Force: forceRetranslate}, parseRevision)
}

type JobOptions struct {
	Force      bool
	FailedOnly bool
}

func (e *Engine) StartJob(bookID string, chapterNum int, options JobOptions, parseRevision *string) error {
	if options.Force && options.FailedOnly {
		return errors.New("补译失败段和强制重译不能同时使用")
	}
	book, err := e.store.GetBook(bookID)
	if err != nil {
		return err
	}
	if parseRevision != nil && *parseRevision != book.ParseRevision {
		return storage.ErrConflict
	}
	st := e.store.GetSettings()
	if err := ValidateTranslation(st); err != nil {
		return err
	}

	if book.ParseStatus != "ready" {
		return errors.New("书籍尚未完成解析，请等待解析完成后再开始翻译")
	}
	if chapterNum < 0 || chapterNum > len(book.Chapters) {
		return errors.New("章节不存在")
	}

	e.mu.Lock()
	if e.status.Running {
		e.mu.Unlock()
		return errors.New("当前已有翻译任务正在运行，请先暂停或等待完成")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancelFunc = cancel
	done := make(chan struct{})
	e.jobDone = done
	scope := "book"
	if chapterNum > 0 {
		scope = "chapter"
	}
	title := book.TitleZh
	if strings.TrimSpace(title) == "" {
		title = book.TitleOrig
	}
	e.activeBlocks = make(map[string]int)
	e.liveDrafts = make(map[string]string)
	e.status = JobStatus{
		Running:    true,
		BookID:     bookID,
		BookTitle:  title,
		Scope:      scope,
		ChapterNum: chapterNum,
		Message:    "正在编排章节与段落批次…",
		StartedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}
	e.mu.Unlock()

	go func() {
		defer close(done)
		defer cancel()
		e.runJob(ctx, book, chapterNum, options, st)
	}()
	return nil
}

func buildStyleInstruction(st storage.AppSettings) string {
	if st.TargetLang != "" && !strings.HasPrefix(canonicalLang(st.TargetLang), "zh-") && !(st.StylePreset == "custom" && strings.TrimSpace(st.CustomPrompt) != "") {
		style := "学术严谨，保留概念间的逻辑关系"
		switch st.StylePreset {
		case "literary":
			style = "流畅自然，保留文学修辞、意象与节奏"
		case "concise":
			style = "简洁清晰，必要时拆分长句"
		}
		return "全文译成" + st.TargetLang + "，符合目标语言表达习惯，" + style + "。忠实原文，不漏译、不增补，保留 Markdown 格式和 <sup>N</sup> 脚注编号。按术语表统一译名。"
	}
	switch st.StylePreset {
	case "literary":
		return "翻译准则：1. 忠实原文全部细节与修辞意象，绝不漏译、缩写或自行发挥；2. 注重中文叙事呼吸感与节奏，脱去外文从句与连体修饰外壳，避免生硬翻译腔；3. 严格保留原有 Markdown 斜体、加粗，以及原文中的 <sup>N</sup> 上标脚注标签（必须继续以 <sup>N</sup> 紧贴对应词语或标点后，不可改写成普通数字）；4. 人名、作品名严格遵守术语表。"
	case "concise":
		return "翻译准则：1. 准确、清晰、简练，长句合理拆分为流畅短句；2. 被动语态自然转换为中文主动句；3. 专业术语前后统一，严格遵守术语表；4. 严格保留原有 Markdown 标记与 <sup>N</sup> 上标脚注标签（不可改写成普通数字）。"
	case "custom":
		if strings.TrimSpace(st.CustomPrompt) != "" {
			return strings.TrimSpace(st.CustomPrompt)
		}
	}
	// Default: "academic" (film theory / humanities publishing standard)
	return "翻译准则：1. 忠实原意，不漏译、不缩写、不擅自增删；2. 只在不拆不足以成句时克制拆解外文多层从句，保留原有逻辑连接；3. 把生硬被动语态转为中文主动句或无主句，避免连续堆砌“的/地/得”与欧化长定语；4. 第一人称复数 we 统一译作“我们”；5. 人名、片名、核心概念严格按术语表，片名/书名首次出现可作“中文名（原名）”；6. 严格保留原有 Markdown 斜体 (*...*)、加粗与 <sup>N</sup> 上标脚注编号（原文中的 <sup>N</sup> 必须在译文中原样保留为 <sup>N</sup> 紧贴对应词语或标点后，不可改成普通数字）；7. 学术概念保持术语性，不口语化，不添加原文没有的解释。"
}

type indexedTerm struct {
	key   string
	entry *storage.GlossaryEntry
}

type glossaryIndex []indexedTerm

func indexGlossary(entries []storage.GlossaryEntry) glossaryIndex {
	index := make(glossaryIndex, 0, len(entries))
	for i := range entries {
		key := strings.ToLower(strings.TrimSpace(entries[i].Source))
		if key != "" && strings.TrimSpace(entries[i].Target) != "" {
			index = append(index, indexedTerm{key, &entries[i]})
		}
	}
	sort.SliceStable(index, func(i, j int) bool { return len(index[i].key) > len(index[j].key) })
	return index
}

func (idx glossaryIndex) match(text string) []storage.GlossaryEntry {
	if len(idx) == 0 {
		return nil
	}
	lower := strings.ToLower(text)
	var hits []storage.GlossaryEntry
	for _, term := range idx {
		if strings.Contains(lower, term.key) {
			hits = append(hits, *term.entry)
			if len(hits) >= 60 {
				break
			}
		}
	}
	return hits
}

func matchGlossary(entries []storage.GlossaryEntry, text string) []storage.GlossaryEntry {
	return indexGlossary(entries).match(text)
}

var (
	reSegExtract    = regexp.MustCompile(`(?s)<seg\s+id=["']?(\d+)["']?\s*>(.*?)</seg>`)
	reSegOpen       = regexp.MustCompile(`<seg\s+id=["']?(\d+)["']?\s*>`)
	reGlossaryBlock = regexp.MustCompile(`(?s)<glossary>(.*?)</glossary>`)
)

func extractGlossaryBlock(raw string) []storage.GlossaryEntry {
	m := reGlossaryBlock.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	return ParseGlossaryText(m[1])
}

// extractPartialSegments parses both completed and currently-streaming <seg id="N"> blocks
// so the UI can display live token-by-token Chinese translation on the paper sheet.
func extractPartialSegments(raw string, count int) []string {
	out := make([]string, count)
	// Strip any trailing <glossary>... section so it never appears inside a segment preview
	if gPos := strings.Index(raw, "<glossary"); gPos >= 0 {
		raw = raw[:gPos]
	}
	locs := reSegOpen.FindAllStringSubmatchIndex(raw, -1)
	for i, loc := range locs {
		idStr := raw[loc[2]:loc[3]]
		idx, err := strconv.Atoi(idStr)
		if err != nil || idx < 1 || idx > count {
			continue
		}
		start := loc[1]
		end := len(raw)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		chunk := raw[start:end]
		if closePos := strings.Index(chunk, "</seg>"); closePos >= 0 {
			chunk = chunk[:closePos]
		} else {
			// Trim incomplete trailing </se... tag fragment
			if lt := strings.LastIndex(chunk, "<"); lt >= 0 && len(chunk)-lt <= 10 {
				tail := chunk[lt:]
				if strings.HasPrefix("</seg>", tail) || strings.HasPrefix("<glossary>", tail) {
					chunk = chunk[:lt]
				}
			}
		}
		out[idx-1] = strings.TrimSpace(chunk)
	}
	return out
}

func (e *Engine) translateSegments(ctx context.Context, st storage.AppSettings, book *storage.BookProject, segs []string, prevContext string, onPartial func([]string)) ([]string, []storage.GlossaryEntry, error) {
	out := make([]string, len(segs))
	if TranslationOnly(st) {
		translated, err := translateTextList(ctx, st, book.Glossary, segs)
		if err != nil {
			return out, nil, err
		}
		if onPartial != nil {
			onPartial(translated)
		}
		return translated, nil, nil
	}
	if len(segs) == 1 {
		var singleDelta func(string)
		if onPartial != nil {
			singleDelta = func(s string) {
				if gPos := strings.Index(s, "<glossary"); gPos >= 0 {
					s = s[:gPos]
				}
				onPartial([]string{strings.TrimSpace(reSegExtract.ReplaceAllString(s, "$2"))})
			}
		}
		tr, err := e.translateSingleText(ctx, st, book, segs[0], false, singleDelta)
		if err != nil {
			return out, nil, err
		}
		out[0] = tr
		return out, nil, nil
	}

	combined := strings.Join(segs, "\n")
	hits := matchGlossary(book.Glossary, combined)

	var sys strings.Builder
	sys.WriteString(fmt.Sprintf("你是一位资深%s图书译者与出版社责编。\n", st.TargetLang))
	sys.WriteString(buildStyleInstruction(st))
	sys.WriteString("\n\n输出格式铁律：\n1. 输入包含若干 <seg id=\"N\">原文</seg> 段落标签。你必须严格一一对应输出相同编号的 <seg id=\"N\">译文</seg>，绝对禁止合并、拆分或遗漏任何 id，不要输出任何额外寒暄或代码块标记。\n2. 在全部 </seg> 之后，如本批新出现重要人名（导演/作者/演员等）、片名/书名或核心理论术语（且不在上方已有术语表中），请追加一个 <glossary> 区块，每行一条「原文 → 定译」（仅收重要专名与核心概念，最多 10 条，勿收普通词汇；如无新术语可省略该区块）。")

	if len(hits) > 0 {
		sys.WriteString("\n\n本段命中术语表（请严格采用以下定译）：\n")
		for _, h := range hits {
			sys.WriteString(fmt.Sprintf("- %s → %s\n", h.Source, h.Target))
		}
	}

	var usr strings.Builder
	if strings.TrimSpace(prevContext) != "" {
		usr.WriteString("<context_do_not_translate>\n")
		usr.WriteString(prevContext)
		usr.WriteString("\n</context_do_not_translate>\n\n")
	}
	usr.WriteString(fmt.Sprintf("请将以下 %d 个段落精准译为%s：\n\n", len(segs), st.TargetLang))
	for i, s := range segs {
		usr.WriteString(fmt.Sprintf("<seg id=\"%d\">%s</seg>\n\n", i+1, s))
	}

	var onDelta func(string)
	if onPartial != nil {
		onDelta = func(accum string) {
			onPartial(extractPartialSegments(accum, len(segs)))
		}
	}

	respText, err := callModel(ctx, st, sys.String(), usr.String(), onDelta)
	if err != nil {
		return out, nil, err
	}

	newTerms := extractGlossaryBlock(respText)
	cleanResp := reGlossaryBlock.ReplaceAllString(respText, "")

	matches := reSegExtract.FindAllStringSubmatch(cleanResp, -1)
	for _, m := range matches {
		idx, err := strconv.Atoi(m[1])
		if err == nil && idx >= 1 && idx <= len(segs) {
			out[idx-1] = strings.TrimSpace(m[2])
		}
	}
	return out, newTerms, nil
}

// ExtractGlossaryFromBook scans translated (or original) excerpts across the book
// and asks the configured AI model to extract/normalize canonical glossary entries,
// merging them into the book's glossary without overwriting existing terms.
func (e *Engine) ExtractGlossaryFromBook(ctx context.Context, bookID string) ([]storage.GlossaryEntry, int, error) {
	st := e.store.GetSettings()
	if err := ValidateAutomatic(st); err != nil {
		return nil, 0, err
	}

	book, err := e.store.GetBook(bookID)
	if err != nil {
		return nil, 0, err
	}
	if len(book.Chapters) == 0 {
		return nil, 0, errors.New("本书尚未完成章节解析")
	}

	// Build up to 3 balanced chunks (~6000 chars each) prioritizing translated pairs,
	// falling back to original excerpts if the book hasn't been translated yet.
	const maxChunkRunes = 6500
	const maxChunks = 3
	var chunks []string
	var cur strings.Builder
	curRunes := 0
	hasTranslated := book.TranslatedCount > 0

	appendLine := func(line string) bool {
		rLen := utf8.RuneCountInString(line)
		if curRunes > 0 && curRunes+rLen > maxChunkRunes {
			chunks = append(chunks, cur.String())
			cur.Reset()
			curRunes = 0
			if len(chunks) >= maxChunks {
				return false
			}
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
		curRunes += rLen + 1
		return true
	}

	// Include book & chapter titles first
	appendLine(fmt.Sprintf("书名：%s | %s（作者：%s）", book.TitleOrig, book.TitleZh, book.Author))
	for _, cs := range book.Chapters {
		ch, err := e.store.GetChapter(bookID, cs.Number)
		if err != nil {
			return nil, 0, fmt.Errorf("读取第 %d 章失败: %w", cs.Number, err)
		}
		if !appendLine(fmt.Sprintf("\n## 第%d章 %s / %s", ch.Number, ch.TitleOrig, ch.TitleZh)) {
			break
		}
		// Sample blocks evenly within this chapter so all chapters get coverage
		var candidates []storage.Block
		for _, blk := range ch.Blocks {
			if !storage.IsTranslatableBlock(blk) {
				continue
			}
			if hasTranslated {
				if strings.TrimSpace(blk.Zh) != "" {
					candidates = append(candidates, blk)
				}
			} else {
				candidates = append(candidates, blk)
			}
		}
		if len(candidates) == 0 {
			continue
		}
		step := 1
		if len(candidates) > 14 {
			step = len(candidates) / 14
		}
		for i := 0; i < len(candidates); i += step {
			blk := candidates[i]
			var line string
			if hasTranslated && strings.TrimSpace(blk.Zh) != "" {
				line = fmt.Sprintf("- 原：%s\n  译：%s", truncateStr(blk.Orig, 220), truncateStr(blk.Zh, 220))
			} else {
				line = fmt.Sprintf("- %s", truncateStr(blk.Orig, 260))
			}
			if !appendLine(line) {
				break
			}
		}
		if len(chunks) >= maxChunks {
			break
		}
	}
	if cur.Len() > 0 && len(chunks) < maxChunks {
		chunks = append(chunks, cur.String())
	}
	if len(chunks) == 0 {
		return book.Glossary, 0, nil
	}

	var sys strings.Builder
	sys.WriteString(fmt.Sprintf("你是一位资深%s图书责编与术语校对专家。\n", st.TargetLang))
	if hasTranslated {
		sys.WriteString("请从以下书稿的原文与已有译文对照片段中，系统提取全书需要统一译名的重要术语表：\n")
		sys.WriteString("1. 重点提取：导演/作者/学者/人物姓名、影片名/书名/期刊名、核心理论与专业术语；\n")
		sys.WriteString("2. 优先沿用译文中已出现且准确的定译（如有明显不统一处，选最通行规范的一版）；\n")
	} else {
		sys.WriteString("请从以下外文书稿片段中，预提取全书需要统一译名的重要术语表，并给出规范的中文定译：\n")
		sys.WriteString("1. 重点提取：导演/作者/学者/人物姓名、影片名/书名/期刊名、核心理论与专业术语；\n")
	}
	sys.WriteString("3. 严格每行一条，格式：`原文 → 定译`（片名/书名可带书名号《》）；\n")
	sys.WriteString("4. 不要普通日常词汇、不要序号、不要解释文字或 Markdown 代码块，仅输出术语行。")

	var existingHint strings.Builder
	if len(book.Glossary) > 0 {
		existingHint.WriteString("\n\n已有术语（无需重复输出）：\n")
		limit := min(len(book.Glossary), 80)
		for i := 0; i < limit; i++ {
			existingHint.WriteString(fmt.Sprintf("- %s → %s\n", book.Glossary[i].Source, book.Glossary[i].Target))
		}
	}

	var collected []storage.GlossaryEntry
	for idx, ck := range chunks {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		usr := fmt.Sprintf("（第 %d/%d 批抽样）%s\n\n%s", idx+1, len(chunks), existingHint.String(), ck)
		resp, err := callModel(ctx, st, sys.String(), usr, nil)
		if err != nil {
			if len(collected) > 0 {
				break
			}
			return nil, 0, err
		}
		resp = strings.TrimSpace(resp)
		if m := reGlossaryBlock.FindStringSubmatch(resp); len(m) >= 2 {
			resp = m[1]
		}
		parsed := ParseGlossaryText(resp)
		collected = append(collected, parsed...)
	}

	return e.store.MergeGlossary(bookID, collected)
}

func (e *Engine) translateSingleText(ctx context.Context, st storage.AppSettings, book *storage.BookProject, orig string, isTitle bool, onDelta func(string)) (string, error) {
	if TranslationOnly(st) {
		parts, err := translateTextList(ctx, st, book.Glossary, []string{orig})
		if err != nil {
			return "", err
		}
		if onDelta != nil {
			onDelta(parts[0])
		}
		return parts[0], nil
	}
	hits := matchGlossary(book.Glossary, orig)
	var sys strings.Builder
	sys.WriteString(fmt.Sprintf("你是一位资深%s图书译者与出版社责编。\n", st.TargetLang))
	sys.WriteString(buildStyleInstruction(st))
	if isTitle {
		sys.WriteString("\n这是一则书籍或章节标题，请直接输出简洁准确的标题译文，不要加书名号或多余引号，不要任何解释。")
	} else {
		sys.WriteString("\n请仅输出对应译文正文，不要输出任何前言、注释说明或代码块包裹。")
	}
	if len(hits) > 0 {
		sys.WriteString("\n\n术语表（请严格采用）：\n")
		for _, h := range hits {
			sys.WriteString(fmt.Sprintf("- %s → %s\n", h.Source, h.Target))
		}
	}

	res, err := callModel(ctx, st, sys.String(), orig, onDelta)
	if err != nil {
		return "", err
	}
	res = strings.TrimSpace(res)
	res = reSegExtract.ReplaceAllString(res, "$2")
	if strings.TrimSpace(res) == "" {
		return "", errors.New("模型返回为空")
	}
	return strings.TrimSpace(res), nil
}

func apiPath(raw, suffix string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	root := strings.TrimRight(u.Path, "/")
	root = strings.TrimSuffix(root, "/chat/completions")
	if !strings.HasSuffix(root, suffix) {
		root += suffix
	}
	u.Path = root
	return u.String()
}

// TranslateSelection intentionally receives no manuscript or stored glossary.
func (e *Engine) TranslateSelection(ctx context.Context, text string) (string, error) {
	st := e.store.GetSettings()
	if err := ValidateTranslation(st); err != nil {
		return "", err
	}
	return e.translateSingleText(ctx, st, &storage.BookProject{}, text, false, nil)
}

func normalizeChatEndpoint(baseURL string) string   { return apiPath(baseURL, "/chat/completions") }
func normalizeModelsEndpoint(baseURL string) string { return apiPath(baseURL, "/models") }

// FetchAPIModels queries an OpenAI-compatible GET /models endpoint to let users
// pick from live available models in API mode.
func FetchAPIModels(ctx context.Context, baseURL, apiKey string) ([]storage.CLIModelOption, error) {
	if _, _, err := apiEndpoint(baseURL); err != nil {
		return nil, err
	}
	endpoint := normalizeModelsEndpoint(baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	client := apiClient(12 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, transportProblem(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, responseError(resp.StatusCode, raw)
	}

	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %w", err)
	}
	seen := map[string]int{}
	var out []storage.CLIModelOption
	for _, m := range parsed.Data {
		appendUniqueModel(&out, seen, storage.CLIModelOption{ID: m.ID})
	}
	for _, m := range parsed.Models {
		id := firstNonEmpty(m.ID, m.Name)
		appendUniqueModel(&out, seen, storage.CLIModelOption{ID: id, Label: m.Name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return nil, errors.New("接口未返回可用模型列表")
	}
	return out, nil
}

func callChatCompletion(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	msgs := []map[string]string{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": userPrompt},
	}
	return callChatMessages(ctx, st, msgs, onDelta, 3)
}

func callChatMessages(ctx context.Context, st storage.AppSettings, messages []map[string]string, onDelta func(string), attempts int) (string, error) {
	if st.Provider == "claude" {
		return claudeMessages(ctx, st, messages, onDelta)
	}
	endpoint := normalizeChatEndpoint(st.BaseURL)
	wantStream := onDelta != nil
	payload := map[string]any{
		"model":    st.Model,
		"messages": messages,

		"stream": wantStream,
	}
	// Several reasoning models reject non-default sampling parameters.
	if allowsTemperature(st) {
		payload["temperature"] = st.Temperature
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	client := apiClient(240 * time.Second)
	var lastErr error

	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if st.Provider == "azure-openai" {
			req.Header.Set("api-key", strings.TrimSpace(st.APIKey))
		} else if strings.TrimSpace(st.APIKey) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(st.APIKey))
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = transportProblem(err)
			if attempt+1 == attempts {
				break
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 2 * time.Second):
				continue
			}
		}

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
			resp.Body.Close()
			lastErr = responseError(resp.StatusCode, raw)
			if attempt+1 == attempts {
				break
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * 2 * time.Second):
				continue
			}
		}
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
			resp.Body.Close()
			return "", responseError(resp.StatusCode, raw)
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/event-stream") {
			if onDelta == nil {
				onDelta = func(string) {}
			}
			result, err := readChatStream(resp.Body, onDelta)
			resp.Body.Close()
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return result, err
		}

		const limit = 4 * 1024 * 1024
		raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		resp.Body.Close()
		if err != nil {
			return "", fmt.Errorf("读取模型响应失败: %w", err)
		}
		if len(raw) > limit {
			return "", errors.New("模型响应超过 4 MB，未保存不完整译文")
		}
		var parsed struct {
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Message      struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return "", fmt.Errorf("解析响应失败: %w", err)
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return "", configurationError{errors.New("模型服务拒绝请求，请检查密钥、权限和模型名称")}
		}
		if len(parsed.Choices) == 0 {
			return "", errors.New("API 未返回任何 choices 内容")
		}
		if err := checkFinishReason(parsed.Choices[0].FinishReason); err != nil {
			return "", err
		}
		res := strings.TrimSpace(parsed.Choices[0].Message.Content)
		if res == "" {
			return "", errors.New("模型返回为空")
		}
		if onDelta != nil && res != "" {
			onDelta(res)
		}
		return res, nil
	}
	return "", lastErr
}

// ValidateAutomatic performs no network requests or process launches.
func ValidateAutomatic(st storage.AppSettings) error {
	switch st.EngineMode {
	case "cli":
		return ValidateCLISettings(st)
	case "api":
		if TranslationOnly(st) {
			return errors.New("当前服务仅支持翻译。对话、查词和提取术语需要切换到通用模型或 CLI")
		}
		return validateAPI(st)
	default:
		return errors.New("请先在翻译设置中选择翻译 API 或本机 CLI")
	}
}

func callModel(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	if st.EngineMode == "cli" {
		return callCLI(ctx, st, systemPrompt, userPrompt, onDelta)
	}
	if err := ValidateAutomatic(st); err != nil {
		return "", err
	}
	return callChatCompletion(ctx, st, systemPrompt, userPrompt, onDelta)
}

func CallLLM(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	return callModel(ctx, st, systemPrompt, userPrompt, onDelta)
}

type ChatTurn struct {
	Role    string
	Content string
}

// The reader owns history. No external session identifiers, implicit resume,
// or retries. CLI and API receive the same bounded conversation.
func CallChatSession(ctx context.Context, st storage.AppSettings, system, question string, history []ChatTurn, onDelta func(string)) (string, error) {
	if st.EngineMode == "cli" {
		var prompt strings.Builder
		for _, turn := range history {
			role := "读者"
			if turn.Role == "assistant" {
				role = "助手"
			}
			fmt.Fprintf(&prompt, "%s：%s\n", role, turn.Content)
		}
		prompt.WriteString(question)
		return callCLI(ctx, st, system, prompt.String(), onDelta)
	}
	if err := ValidateAutomatic(st); err != nil {
		return "", err
	}
	msgs := make([]map[string]string, 0, len(history)+2)
	msgs = append(msgs, map[string]string{"role": "system", "content": system})
	for _, turn := range history {
		role := "user"
		if turn.Role == "assistant" {
			role = "assistant"
		}
		msgs = append(msgs, map[string]string{"role": role, "content": turn.Content})
	}
	msgs = append(msgs, map[string]string{"role": "user", "content": question})
	return callChatMessages(ctx, st, msgs, onDelta, 1)
}

func TestLLMConnection(ctx context.Context, st storage.AppSettings) (string, int64, error) {
	start := time.Now()
	if st.EngineMode == "api" {
		if err := ValidateTranslation(st); err != nil {
			return "", 0, err
		}
		example := sampleText(st)
		var reply string
		var err error
		if TranslationOnly(st) {
			var rows []string
			rows, err = translateTextList(ctx, st, nil, []string{example})
			if err == nil {
				reply = rows[0]
			}
		} else {
			reply, err = CallChatSession(ctx, st, "请将下一句话翻译成"+st.TargetLang+"，只输出译文。", example, nil, nil)
		}
		return reply, time.Since(start).Milliseconds(), err
	}
	reply, err := CallChatSession(ctx, st, "只回答简短中文。", "请仅回复「连接成功」。", nil, func(string) {})
	if err != nil {
		return "", 0, err
	}
	return reply, time.Since(start).Milliseconds(), nil
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

var (
	reGlossarySep    = regexp.MustCompile(`\s*(?:→|=>|->|\t)\s*`)
	reGlossaryPrefix = regexp.MustCompile(`^(?:[-*•·]\s+|\d+[.)、]\s*)`)
)

func ParseGlossaryText(raw string) []storage.GlossaryEntry {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var out []storage.GlossaryEntry
	seen := map[string]bool{}
	for _, ln := range lines {
		line := strings.TrimSpace(ln)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "```") {
			continue
		}
		line = reGlossaryPrefix.ReplaceAllString(line, "")
		note := ""
		if idx := strings.Index(line, " #"); idx > 0 {
			note = strings.TrimSpace(line[idx+2:])
			line = strings.TrimSpace(line[:idx])
		}
		parts := reGlossarySep.Split(line, 2)
		if len(parts) != 2 {
			continue
		}
		src := strings.Trim(strings.TrimSpace(parts[0]), "`")
		dst := strings.Trim(strings.TrimSpace(parts[1]), "`")
		key := strings.ToLower(src)
		if src != "" && dst != "" && !seen[key] {
			seen[key] = true
			out = append(out, storage.GlossaryEntry{Source: src, Target: dst, Note: note})
		}
	}
	return out
}

func FormatGlossaryText(entries []storage.GlossaryEntry) string {
	var b strings.Builder
	b.WriteString("# 术语表（格式：原文 → 定译）\n")
	for _, e := range entries {
		if e.Note != "" {
			b.WriteString(fmt.Sprintf("%s → %s  # %s\n", e.Source, e.Target, e.Note))
		} else {
			b.WriteString(fmt.Sprintf("%s → %s\n", e.Source, e.Target))
		}
	}
	return b.String()
}

var reParenGloss = regexp.MustCompile(`（[^）]{1,45}）|\([^)]{1,45}\)`)

func RunBookQA(store *storage.Store, bookID string) (*storage.QAReport, error) {
	book, chapters, err := store.Snapshot(bookID)
	if err != nil {
		return nil, err
	}
	rep := &storage.QAReport{
		BookID: bookID,
		Issues: []storage.QAIssue{},
	}

	terms := indexGlossary(book.Glossary)
	for i := range chapters {
		ch := &chapters[i]
		for _, blk := range ch.Blocks {
			if !storage.IsTranslatableBlock(blk) {
				continue
			}
			rep.TotalBlocks++
			zh := strings.TrimSpace(blk.Zh)
			if zh == "" {
				rep.Untranslated++
				continue
			}
			rep.TranslatedCount++

			// 1. Glossary adherence check
			hits := terms.match(blk.Orig)
			for _, h := range hits {
				rep.GlossaryHits++
				// Strip《》from target when comparing flexible title citations
				bareTarget := strings.Trim(h.Target, "《》\"'“”")
				if bareTarget != "" && !strings.Contains(zh, bareTarget) {
					rep.WarnCount++
					if len(rep.Issues) < 120 {
						rep.Issues = append(rep.Issues, storage.QAIssue{
							ChapterNum: ch.Number,
							BlockID:    blk.ID,
							Severity:   "warn",
							Message:    fmt.Sprintf("原文含术语「%s」，译文未检出定译「%s」", h.Source, h.Target),
						})
					}
				}
			}

			// 2. Leftover kana check for Japanese books
			if book.SourceLang == "ja" {
				stripped := reParenGloss.ReplaceAllString(zh, "")
				for _, r := range stripped {
					if r >= 0x3040 && r <= 0x30FF {
						rep.WarnCount++
						if len(rep.Issues) < 120 {
							rep.Issues = append(rep.Issues, storage.QAIssue{
								ChapterNum: ch.Number,
								BlockID:    blk.ID,
								Severity:   "warn",
								Message:    "译文疑似残留未译日文假名",
							})
						}
						break
					}
				}
			}

			// 3. Untranslated long English leak
			if book.SourceLang == "en" && utf8.RuneCountInString(blk.Orig) > 120 {
				var cjk, latin int
				for _, r := range zh {
					if unicode.Is(unicode.Han, r) {
						cjk++
					} else if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
						latin++
					}
				}
				if latin > 80 && cjk < 8 {
					rep.HardCount++
					if len(rep.Issues) < 120 {
						rep.Issues = append(rep.Issues, storage.QAIssue{
							ChapterNum: ch.Number,
							BlockID:    blk.ID,
							Severity:   "hard",
							Message:    "译文几乎全为拉丁字母，疑似模型原样复读未翻译",
						})
					}
				}
			}
		}
	}
	return rep, nil
}
