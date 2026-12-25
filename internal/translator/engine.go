package translator

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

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
	chapLocks    sync.Map // key: "bookID:chapNum" -> *sync.Mutex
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
		e.status.Message = "正在暂停，已译段落均已保存…"
		e.status.UpdatedAt = time.Now()
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *Engine) getChapMutex(bookID string, chapNum int) *sync.Mutex {
	key := fmt.Sprintf("%s:%d", bookID, chapNum)
	v, _ := e.chapLocks.LoadOrStore(key, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (e *Engine) updateStatus(mut func(st *JobStatus)) {
	e.mu.Lock()
	mut(&e.status)
	e.status.UpdatedAt = time.Now()
	snap := e.status
	cb := e.onTray
	e.mu.Unlock()

	if cb != nil {
		tip := "PandBooks - 空闲"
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

type batchTask struct {
	chapNum      int
	blockIndices []int
	contextOrig  string
}

func (e *Engine) StartTranslate(bookID string, chapterNum int, forceRetranslate bool) error {
	st := e.store.GetSettings()
	if st.EngineMode == "cli" {
		if err := ValidateCLISettings(st); err != nil {
			return err
		}
	} else {
		if strings.TrimSpace(st.BaseURL) == "" || strings.TrimSpace(st.Model) == "" {
			return errors.New("请先在「设置」中配置大模型接口地址与模型名称")
		}
		if strings.TrimSpace(st.APIKey) == "" && !strings.Contains(st.BaseURL, "127.0.0.1") && !strings.Contains(st.BaseURL, "localhost") {
			return errors.New("请先在「设置」中填入大模型 API Key，或切换为「本机 CLI 直连」免 Key 翻译")
		}
	}

	book, err := e.store.GetBook(bookID)
	if err != nil {
		return err
	}
	if book.ParseStatus != "ready" {
		return errors.New("书籍尚未完成解析，请等待解析完成后再开始翻译")
	}

	e.mu.Lock()
	if e.status.Running {
		e.mu.Unlock()
		return errors.New("当前已有翻译任务正在运行，请先暂停或等待完成")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancelFunc = cancel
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

	go e.runJob(ctx, bookID, chapterNum, forceRetranslate)
	return nil
}

func (e *Engine) runJob(ctx context.Context, bookID string, onlyChap int, force bool) {
	defer func() {
		e.mu.Lock()
		e.activeBlocks = make(map[string]int)
		e.liveDrafts = make(map[string]string)
		e.mu.Unlock()
		e.updateStatus(func(st *JobStatus) {
			st.Running = false
			st.ActiveBatches = 0
			if errors.Is(ctx.Err(), context.Canceled) {
				st.Message = fmt.Sprintf("已暂停（已完成 %d / %d 段，下次点击自动续译）", st.DoneJobs, st.TotalJobs)
			} else if st.ErrorJobs > 0 {
				st.Message = fmt.Sprintf("本轮结束：成功 %d 段，失败 %d 段（可点击继续重试失败段）", st.DoneJobs, st.ErrorJobs)
			} else {
				st.Message = fmt.Sprintf("翻译完成（共译完 %d 段）", st.DoneJobs)
			}
		})
	}()

	book, err := e.store.GetBook(bookID)
	if err != nil {
		e.updateStatus(func(st *JobStatus) { st.LastError = err.Error() })
		return
	}
	settings := e.store.GetSettings()

	var tasks []batchTask
	var titleChaps []int
	totalBlocksToDo := 0

	for _, csum := range book.Chapters {
		if onlyChap > 0 && csum.Number != onlyChap {
			continue
		}
		ch, err := e.store.GetChapter(bookID, csum.Number)
		if err != nil {
			continue
		}

		if (strings.TrimSpace(ch.TitleZh) == "" || force) && strings.TrimSpace(ch.TitleOrig) != "" {
			titleChaps = append(titleChaps, ch.Number)
		}

		var curIndices []int
		curChars := 0
		maxChars := settings.BatchMaxChars
		if maxChars < 500 {
			maxChars = 1800
		}

		flush := func() {
			if len(curIndices) == 0 {
				return
			}
			firstIdx := curIndices[0]
			var ctxParts []string
			for k := max(0, firstIdx-2); k < firstIdx; k++ {
				if storage.IsTranslatableBlock(ch.Blocks[k]) {
					ctxParts = append(ctxParts, ch.Blocks[k].Orig)
				}
			}
			cp := make([]int, len(curIndices))
			copy(cp, curIndices)
			tasks = append(tasks, batchTask{
				chapNum:      ch.Number,
				blockIndices: cp,
				contextOrig:  strings.Join(ctxParts, "\n"),
			})
			totalBlocksToDo += len(cp)
			curIndices = nil
			curChars = 0
		}

		for idx, blk := range ch.Blocks {
			if !storage.IsTranslatableBlock(blk) {
				flush()
				continue
			}
			alreadyDone := !force && strings.TrimSpace(blk.Zh) != "" && (blk.Status == "done" || blk.Status == "edited")
			if alreadyDone || (!force && blk.Status == "edited") {
				flush()
				continue
			}
			bLen := utf8.RuneCountInString(blk.Orig)
			if len(curIndices) > 0 && (curChars+bLen > maxChars || len(curIndices) >= 8) {
				flush()
			}
			curIndices = append(curIndices, idx)
			curChars += bLen
		}
		flush()
	}

	if len(tasks) == 0 {
		e.updateStatus(func(st *JobStatus) {
			st.TotalJobs = 0
			st.DoneJobs = 0
			st.Message = "全部段落均已译完，无需重复翻译"
		})
		return
	}

	e.updateStatus(func(st *JobStatus) {
		st.TotalJobs = totalBlocksToDo
		st.DoneJobs = 0
		st.TotalBatches = len(tasks)
		st.DoneBatches = 0
		st.ChapterNum = tasks[0].chapNum
		st.Message = fmt.Sprintf("正在启动第 %d 章 · 共 %d 段（%d 批，并发 %d）", tasks[0].chapNum, totalBlocksToDo, len(tasks), settings.Concurrency)
	})

	workers := settings.Concurrency
	if workers < 1 {
		workers = 2
	}
	if workers > len(tasks) {
		workers = len(tasks)
	}

	taskCh := make(chan batchTask, len(tasks))
	for _, t := range tasks {
		taskCh <- t
	}
	close(taskCh)

	var doneCount int64
	var errCount int64
	var doneBatches int64
	var wg sync.WaitGroup

	// Translate book title & chapter titles asynchronously so Chapter 1 paragraphs start streaming immediately!
	wg.Add(1)
	go func() {
		defer wg.Done()
		if strings.TrimSpace(book.TitleZh) == "" && strings.TrimSpace(book.TitleOrig) != "" && ctx.Err() == nil {
			if bzh, err := e.translateSingleText(ctx, settings, book, book.TitleOrig, true, nil); err == nil && strings.TrimSpace(bzh) != "" {
				if freshBook, err2 := e.store.GetBook(bookID); err2 == nil {
					freshBook.TitleZh = strings.TrimSpace(bzh)
					_ = e.store.SaveBook(freshBook)
				}
			}
		}
		for _, cnum := range titleChaps {
			if ctx.Err() != nil {
				return
			}
			ch, err := e.store.GetChapter(bookID, cnum)
			if err != nil || strings.TrimSpace(ch.TitleOrig) == "" {
				continue
			}
			if tzh, err := e.translateSingleText(ctx, settings, book, ch.TitleOrig, true, nil); err == nil && strings.TrimSpace(tzh) != "" {
				mu := e.getChapMutex(bookID, cnum)
				mu.Lock()
				if fresh, err2 := e.store.GetChapter(bookID, cnum); err2 == nil {
					fresh.TitleZh = strings.TrimSpace(tzh)
					_, _ = e.store.SaveChapterAndRefreshStats(bookID, fresh)
				}
				mu.Unlock()
			}
		}
	}()

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range taskCh {
				if ctx.Err() != nil {
					return
				}
				latestBook, err := e.store.GetBook(bookID)
				if err != nil {
					continue
				}
				latestSettings := e.store.GetSettings()
				okBlocks, failBlocks, lastErr := e.executeBatch(ctx, latestSettings, latestBook, task)
				if ctx.Err() != nil {
					return
				}
				d := atomic.AddInt64(&doneCount, int64(okBlocks))
				f := atomic.AddInt64(&errCount, int64(failBlocks))
				db := atomic.AddInt64(&doneBatches, 1)
				e.updateStatus(func(st *JobStatus) {
					st.DoneJobs = int(d)
					st.ErrorJobs = int(f)
					st.DoneBatches = int(db)
					st.ChapterNum = task.chapNum
					st.Message = fmt.Sprintf("正在译制第 %d 章 · 已完 %d / %d 段（%d/%d 批）", task.chapNum, d, st.TotalJobs, db, st.TotalBatches)
					if lastErr != nil {
						st.LastError = lastErr.Error()
					}
				})
			}
		}()
	}

	wg.Wait()
}

func (e *Engine) executeBatch(ctx context.Context, settings storage.AppSettings, book *storage.BookProject, task batchTask) (int, int, error) {
	mu := e.getChapMutex(book.ID, task.chapNum)
	mu.Lock()
	ch, err := e.store.GetChapter(book.ID, task.chapNum)
	mu.Unlock()
	if err != nil {
		return 0, len(task.blockIndices), err
	}

	origTexts := make([]string, len(task.blockIndices))
	blockIDs := make([]string, len(task.blockIndices))
	for i, bIdx := range task.blockIndices {
		origTexts[i] = ch.Blocks[bIdx].Orig
		blockIDs[i] = ch.Blocks[bIdx].ID
	}

	e.markBatchStart(blockIDs, task.chapNum)
	defer e.markBatchEnd(blockIDs)

	onStreamSegs := func(partials []string) {
		for i, txt := range partials {
			if i < len(blockIDs) && strings.TrimSpace(txt) != "" {
				e.updateLiveDraft(blockIDs[i], txt)
			}
		}
	}

	results, newTerms, batchErr := e.translateSegments(ctx, settings, book, origTexts, task.contextOrig, onStreamSegs)
	if ctx.Err() != nil {
		return 0, 0, ctx.Err()
	}

	// Any segment missing from batch response is retried individually for 100% alignment guarantee
	for i := range origTexts {
		if strings.TrimSpace(results[i]) == "" {
			idx := i
			if single, err2 := e.translateSingleText(ctx, settings, book, origTexts[idx], false, func(s string) {
				if idx < len(blockIDs) {
					e.updateLiveDraft(blockIDs[idx], s)
				}
			}); err2 == nil && strings.TrimSpace(single) != "" {
				results[idx] = single
				batchErr = nil
			} else if err2 != nil {
				batchErr = err2
			}
		}
	}

	mu.Lock()
	defer mu.Unlock()
	fresh, err := e.store.GetChapter(book.ID, task.chapNum)
	if err != nil {
		return 0, len(task.blockIndices), err
	}

	okCnt, failCnt := 0, 0
	for i, bIdx := range task.blockIndices {
		if bIdx >= len(fresh.Blocks) {
			continue
		}
		// Never overwrite manual edits made while batch was in-flight
		if fresh.Blocks[bIdx].Status == "edited" {
			okCnt++
			continue
		}
		tr := strings.TrimSpace(results[i])
		if tr != "" {
			fresh.Blocks[bIdx].Zh = tr
			fresh.Blocks[bIdx].Status = "done"
			fresh.Blocks[bIdx].Error = ""
			okCnt++
		} else {
			fresh.Blocks[bIdx].Status = "error"
			if batchErr != nil {
				fresh.Blocks[bIdx].Error = batchErr.Error()
			} else {
				fresh.Blocks[bIdx].Error = "模型返回为空"
			}
			failCnt++
		}
	}

	_, _ = e.store.SaveChapterAndRefreshStats(book.ID, fresh)
	if len(newTerms) > 0 {
		_, _, _ = e.store.MergeGlossary(book.ID, newTerms)
	}
	return okCnt, failCnt, batchErr
}

func (e *Engine) TranslateSingleBlock(ctx context.Context, bookID string, chapNum int, blockID string) (*storage.Block, *storage.BookProject, error) {
	settings := e.store.GetSettings()
	book, err := e.store.GetBook(bookID)
	if err != nil {
		return nil, nil, err
	}
	ch, err := e.store.GetChapter(bookID, chapNum)
	if err != nil {
		return nil, nil, err
	}
	targetIdx := -1
	for i := range ch.Blocks {
		if ch.Blocks[i].ID == blockID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return nil, nil, errors.New("未找到对应段落")
	}

	tr, err := e.translateSingleText(ctx, settings, book, ch.Blocks[targetIdx].Orig, ch.Blocks[targetIdx].Type == "heading", nil)
	if err != nil {
		return nil, nil, err
	}

	mu := e.getChapMutex(bookID, chapNum)
	mu.Lock()
	defer mu.Unlock()
	fresh, err := e.store.GetChapter(bookID, chapNum)
	if err != nil {
		return nil, nil, err
	}
	fresh.Blocks[targetIdx].Zh = strings.TrimSpace(tr)
	fresh.Blocks[targetIdx].Status = "done"
	fresh.Blocks[targetIdx].Error = ""
	updatedBook, err := e.store.SaveChapterAndRefreshStats(bookID, fresh)
	if err != nil {
		return nil, nil, err
	}
	blk := fresh.Blocks[targetIdx]
	return &blk, updatedBook, nil
}

func buildStyleInstruction(st storage.AppSettings) string {
	switch st.StylePreset {
	case "literary":
		return "翻译准则：1. 忠实原文全部细节与修辞意象，绝不漏译、缩写或自行发挥；2. 注重中文叙事呼吸感与节奏，脱去外文从句与连体修饰外壳，避免生硬翻译腔；3. 保留原有 Markdown 斜体、加粗与 <sup>/[^n] 脚注编号；4. 人名、作品名严格遵守术语表。"
	case "concise":
		return "翻译准则：1. 准确、清晰、简练，长句合理拆分为流畅短句；2. 被动语态自然转换为中文主动句；3. 专业术语前后统一，严格遵守术语表；4. 保留原有 Markdown 标记与脚注编号。"
	case "custom":
		if strings.TrimSpace(st.CustomPrompt) != "" {
			return strings.TrimSpace(st.CustomPrompt)
		}
	}
	// Default: "academic" (film theory / humanities publishing standard)
	return "翻译准则：1. 忠实原意，不漏译、不缩写、不擅自增删；2. 只在不拆不足以成句时克制拆解外文多层从句，保留原有逻辑连接；3. 把生硬被动语态转为中文主动句或无主句，避免连续堆砌“的/地/得”与欧化长定语；4. 第一人称复数 we 统一译作“我们”；5. 人名、片名、核心概念严格按术语表，片名/书名首次出现可作“中文名（原名）”；6. 严格保留原有 Markdown 斜体 (*...*)、加粗与 <sup>/[^n] 脚注编号；7. 学术概念保持术语性，不口语化，不添加原文没有的解释。"
}

func matchGlossary(entries []storage.GlossaryEntry, text string) []storage.GlossaryEntry {
	if len(entries) == 0 {
		return nil
	}
	sorted := make([]storage.GlossaryEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i].Source) > len(sorted[j].Source)
	})
	lower := strings.ToLower(text)
	var hits []storage.GlossaryEntry
	for _, g := range sorted {
		src := strings.TrimSpace(g.Source)
		if src == "" || strings.TrimSpace(g.Target) == "" {
			continue
		}
		if strings.Contains(lower, strings.ToLower(src)) {
			hits = append(hits, g)
			if len(hits) >= 60 {
				break
			}
		}
	}
	return hits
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
	if st.EngineMode == "cli" {
		if err := ValidateCLISettings(st); err != nil {
			return nil, 0, err
		}
	} else {
		if strings.TrimSpace(st.BaseURL) == "" || strings.TrimSpace(st.Model) == "" {
			return nil, 0, errors.New("请先在「设置」中配置大模型或切换本机 CLI")
		}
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
			continue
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
	return strings.TrimSpace(res), nil
}

func normalizeChatEndpoint(baseURL string) string {
	u := strings.TrimSpace(strings.TrimRight(baseURL, "/"))
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	return u + "/chat/completions"
}

func callChatCompletion(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	endpoint := normalizeChatEndpoint(st.BaseURL)
	wantStream := onDelta != nil
	payload := map[string]any{
		"model": st.Model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature": st.Temperature,
		"stream":      wantStream,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	client := &http.Client{Timeout: 240 * time.Second}
	var lastErr error

	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.TrimSpace(st.APIKey) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(st.APIKey))
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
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
			lastErr = fmt.Errorf("API 状态码 %d: %s", resp.StatusCode, truncateStr(string(raw), 240))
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
			return "", fmt.Errorf("API 错误 (%d): %s", resp.StatusCode, truncateStr(string(raw), 300))
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if wantStream && strings.Contains(ct, "text/event-stream") {
			var sb strings.Builder
			lastEmit := time.Time{}
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(make([]byte, 32*1024), 2*1024*1024)
			for scanner.Scan() {
				ln := strings.TrimSpace(scanner.Text())
				if !strings.HasPrefix(ln, "data:") {
					continue
				}
				data := strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
				if data == "" || data == "[DONE]" {
					continue
				}
				var chunk struct {
					Choices []struct {
						Delta struct {
							Content string `json:"content"`
						} `json:"delta"`
					} `json:"choices"`
				}
				if json.Unmarshal([]byte(data), &chunk) == nil && len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
					sb.WriteString(chunk.Choices[0].Delta.Content)
					if time.Since(lastEmit) >= 120*time.Millisecond {
						lastEmit = time.Now()
						onDelta(sb.String())
					}
				}
			}
			resp.Body.Close()
			final := strings.TrimSpace(sb.String())
			if final != "" {
				onDelta(final)
				return final, nil
			}
			lastErr = errors.New("流式响应返回为空")
			continue
		}

		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		resp.Body.Close()

		var parsed struct {
			Choices []struct {
				Message struct {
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
			return "", errors.New(parsed.Error.Message)
		}
		if len(parsed.Choices) == 0 {
			return "", errors.New("API 未返回任何 choices 内容")
		}
		res := strings.TrimSpace(parsed.Choices[0].Message.Content)
		if onDelta != nil && res != "" {
			onDelta(res)
		}
		return res, nil
	}
	return "", lastErr
}

func callModel(ctx context.Context, st storage.AppSettings, systemPrompt, userPrompt string, onDelta func(string)) (string, error) {
	if st.EngineMode == "cli" {
		return callCLI(ctx, st, systemPrompt, userPrompt, onDelta)
	}
	return callChatCompletion(ctx, st, systemPrompt, userPrompt, onDelta)
}

func TestLLMConnection(ctx context.Context, st storage.AppSettings) (string, int64, error) {
	if st.EngineMode == "cli" {
		if err := ValidateCLISettings(st); err != nil {
			return "", 0, err
		}
	} else if strings.TrimSpace(st.BaseURL) == "" || strings.TrimSpace(st.Model) == "" {
		return "", 0, errors.New("请填写 Base URL 和模型名称")
	}
	start := time.Now()
	reply, err := callModel(
		ctx,
		st,
		"You are a book translation assistant. Reply concisely with ONLY the Chinese translation, no quotes or notes.",
		"请将“Cinema is sculpting in time.”译为简体中文（仅输出译文）。",
		nil,
	)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return "", ms, err
	}
	return reply, ms, nil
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
	book, err := store.GetBook(bookID)
	if err != nil {
		return nil, err
	}
	rep := &storage.QAReport{
		BookID: bookID,
		Issues: []storage.QAIssue{},
	}

	for _, csum := range book.Chapters {
		ch, err := store.GetChapter(bookID, csum.Number)
		if err != nil {
			continue
		}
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
			hits := matchGlossary(book.Glossary, blk.Orig)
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
