package translator

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode/utf8"

	"bookpress/internal/storage"
)

// The immutable source snapshot protects against both reordered blocks and
// in-flight edits. Batches contain a contiguous slice of the original chapter.
type batchTask struct {
	chapNum, start     int
	blocks             []storage.Block
	contextOrig        string
	titleOrig, titleZh string // title tasks have no blocks; chapter 0 is the book
}

type batchResult struct {
	saved, failed, skipped int
	err                    error
	fatal                  bool
}

func (e *Engine) planJob(ctx context.Context, book *storage.BookProject, onlyChap, maxChars, maxItems int, options JobOptions) ([]batchTask, error) {
	var tasks []batchTask
	if !options.FailedOnly && strings.TrimSpace(book.TitleZh) == "" && strings.TrimSpace(book.TitleOrig) != "" {
		tasks = append(tasks, batchTask{titleOrig: book.TitleOrig, titleZh: book.TitleZh})
	}
	for _, sum := range book.Chapters {
		if onlyChap > 0 && sum.Number != onlyChap {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ch, err := e.store.GetChapter(book.ID, sum.Number)
		if err != nil {
			return nil, fmt.Errorf("读取第 %d 章失败: %w", sum.Number, err)
		}
		if !options.FailedOnly && !ch.TitleEdited && (strings.TrimSpace(ch.TitleZh) == "" || options.Force) && strings.TrimSpace(ch.TitleOrig) != "" {
			tasks = append(tasks, batchTask{chapNum: ch.Number, titleOrig: ch.TitleOrig, titleZh: ch.TitleZh})
		}
		start, chars := -1, 0
		flush := func(end int) {
			if start < 0 {
				return
			}
			var prev []string
			for i := max(0, start-2); i < start; i++ {
				if storage.IsTranslatableBlock(ch.Blocks[i]) {
					prev = append(prev, ch.Blocks[i].Orig)
				}
			}
			tasks = append(tasks, batchTask{chapNum: ch.Number, start: start, blocks: ch.Blocks[start:end], contextOrig: strings.Join(prev, "\n")})
			start, chars = -1, 0
		}
		for i, blk := range ch.Blocks {
			translated := strings.TrimSpace(blk.Zh) != ""
			if !storage.IsTranslatableBlock(blk) || blk.Status == "edited" ||
				(!options.Force && translated) || (options.FailedOnly && blk.Status != "error") {
				flush(i)
				continue
			}
			// Never send an entire failed group again. Keep each retry independent
			// so a slow paragraph cannot take the neighboring results with it.
			if !options.Force && blk.Status == "error" {
				flush(i)
				tasks = append(tasks, batchTask{chapNum: ch.Number, start: i, blocks: ch.Blocks[i : i+1]})
				continue
			}
			n := utf8.RuneCountInString(blk.Orig)
			if start >= 0 && (chars+n > maxChars || i-start >= maxItems) {
				flush(i)
			}
			if start < 0 {
				start = i
			}
			chars += n
		}
		flush(len(ch.Blocks))
	}
	return tasks, nil
}

func (e *Engine) runJob(parent context.Context, book *storage.BookProject, onlyChap int, options JobOptions, settings storage.AppSettings) {
	ctx, stop := context.WithCancelCause(parent)
	defer stop(nil)
	defer func() {
		e.updateStatus(func(st *JobStatus) {
			clear(e.activeBlocks)
			clear(e.liveDrafts)
			e.cancelFunc, e.jobDone = nil, nil
			st.Running, st.ActiveBatches = false, 0
			switch cause := context.Cause(ctx); {
			case errors.Is(cause, context.Canceled):
				st.Message = fmt.Sprintf("已暂停（已保存 %d / %d 段，下次点击自动续译）", st.DoneJobs, st.TotalJobs)
			case cause != nil:
				st.LastError = cause.Error()
				st.Message = fmt.Sprintf("翻译中止，已保存 %d 段 · %s", st.DoneJobs, cause)
			case st.ErrorJobs > 0 || st.TitleErrors > 0:
				st.Message = fmt.Sprintf("本轮已保存 %d 段，失败 %d 段、%d 个标题，可继续重试", st.DoneJobs, st.ErrorJobs, st.TitleErrors)
			case st.SkippedJobs > 0:
				st.Message = fmt.Sprintf("已保存 %d 段，保留 %d 段并发修改", st.DoneJobs, st.SkippedJobs)
			case st.TotalJobs == 0:
				st.Message = "没有需要翻译的正文段落"
			default:
				st.Message = fmt.Sprintf("翻译完成（已保存 %d 段）", st.DoneJobs)
			}
		})
	}()
	maxChars, maxItems := settings.BatchMaxChars, 8
	if options.FailedOnly {
		settings.Concurrency = 1
	}
	if TranslationOnly(settings) {
		// Keep a job on one service. Commit single-input APIs after every
		// paragraph so a later quota error cannot discard a paid translation.
		limit := limitsFor(settings.Provider)
		maxChars, maxItems = min(maxChars, limit.chars), limit.items
		settings.Concurrency = 1
		ctx = withPacing(ctx, limit.interval)
	}
	tasks, err := e.planJob(ctx, book, onlyChap, maxChars, maxItems, options)
	if err != nil {
		stop(err)
		return
	}
	if len(tasks) == 0 {
		return
	}
	e.updateStatus(func(st *JobStatus) {
		for _, task := range tasks {
			if len(task.blocks) > 0 {
				st.TotalJobs += len(task.blocks)
				st.TotalBatches++
			}
		}
		st.Message = fmt.Sprintf("正在译制 · 共 %d 段（%d 批，并发 %d）", st.TotalJobs, st.TotalBatches, settings.Concurrency)
	})

	// Titles share the concurrency limit with body text. A fatal storage or
	// configuration error cancels all outstanding requests for this job.
	work := make(chan batchTask)
	var wg sync.WaitGroup
	for range min(max(1, settings.Concurrency), len(tasks)) {
		wg.Go(func() {
			for task := range work {
				if ctx.Err() != nil {
					return
				}
				current, err := e.store.GetBook(book.ID)
				if err != nil {
					stop(err)
					return
				}
				if current.ParseRevision != book.ParseRevision {
					stop(storage.ErrConflict)
					return
				}
				var res batchResult
				if len(task.blocks) == 0 {
					res = e.executeTitle(ctx, settings, current, task)
				} else {
					res = e.executeBatch(ctx, settings, current, task)
				}
				if errors.Is(res.err, context.Canceled) && ctx.Err() != nil {
					return
				}
				e.updateStatus(func(st *JobStatus) {
					if len(task.blocks) > 0 {
						st.DoneJobs += res.saved
						st.ErrorJobs += res.failed
						st.SkippedJobs += res.skipped
						st.DoneBatches++
						st.ChapterNum = task.chapNum
						st.Message = fmt.Sprintf("正在译制第 %d 章 · 已保存 %d / %d 段（%d/%d 批）", task.chapNum, st.DoneJobs, st.TotalJobs, st.DoneBatches, st.TotalBatches)
					} else if res.err != nil {
						st.TitleErrors++
					}
					if res.err != nil {
						st.LastError = res.err.Error()
					}
				})
				if res.fatal || isConfigurationError(res.err) || (res.err != nil && TranslationOnly(settings)) {
					stop(res.err)
					return
				}
			}
		})
	}
dispatch:
	for _, t := range tasks {
		select {
		case work <- t:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(work)
	wg.Wait()
}

var errSuperseded = errors.New("已保留更新后的内容")

func (e *Engine) executeTitle(ctx context.Context, settings storage.AppSettings, book *storage.BookProject, t batchTask) batchResult {
	if t.chapNum == 0 && (book.TitleOrig != t.titleOrig || book.TitleZh != t.titleZh) {
		return batchResult{}
	}
	title, err := e.translateSingleText(ctx, settings, book, t.titleOrig, true, nil)
	if err != nil {
		return batchResult{err: err}
	}
	if t.chapNum == 0 {
		_, err = e.store.UpdateBook(book.ID, func(cur *storage.BookProject) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if cur.ParseRevision != book.ParseRevision {
				return storage.ErrConflict
			}
			if cur.TitleOrig != t.titleOrig || cur.TitleZh != t.titleZh {
				return errSuperseded
			}
			cur.TitleZh = title
			return nil
		})
	} else {
		_, err = e.store.UpdateChapter(book.ID, t.chapNum, func(ch *storage.Chapter, cur *storage.BookProject) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if cur.ParseRevision != book.ParseRevision {
				return storage.ErrConflict
			}
			if ch.TitleEdited || ch.TitleOrig != t.titleOrig || ch.TitleZh != t.titleZh {
				return errSuperseded
			}
			ch.TitleZh = title
			return nil
		})
	}
	if errors.Is(err, errSuperseded) {
		return batchResult{}
	}
	return batchResult{err: err, fatal: err != nil}
}

func (e *Engine) executeBatch(ctx context.Context, settings storage.AppSettings, book *storage.BookProject, task batchTask) batchResult {
	orig := make([]string, len(task.blocks))
	ids := make([]string, len(task.blocks))
	for i, blk := range task.blocks {
		orig[i], ids[i] = blk.Orig, blk.ID
	}
	e.markBatchStart(ids, task.chapNum)
	defer e.markBatchEnd(ids)
	results, terms, batchErr := e.translateSegments(ctx, settings, book, orig, task.contextOrig, func(parts []string) {
		for i, txt := range parts {
			if i < len(ids) {
				e.updateLiveDraft(ids[i], txt)
			}
		}
	})
	if ctx.Err() != nil {
		return batchResult{err: ctx.Err()}
	}
	if isConfigurationError(batchErr) || (batchErr != nil && TranslationOnly(settings)) {
		return batchResult{err: batchErr, failed: len(ids)}
	}

	// Only a successful multi-segment reply can have missing tags. Repeating a
	// failed HTTP request once per segment wastes quota and amplifies outages.
	failures := make([]error, len(ids))
	for i := range orig {
		if strings.TrimSpace(results[i]) != "" {
			continue
		}
		failures[i] = batchErr
		if batchErr == nil && len(ids) > 1 {
			results[i], failures[i] = e.translateSingleText(ctx, settings, book, orig[i], false, func(s string) { e.updateLiveDraft(ids[i], s) })
			if ctx.Err() != nil {
				return batchResult{err: ctx.Err()}
			}
			if isConfigurationError(failures[i]) {
				return batchResult{err: failures[i], failed: len(ids)}
			}
		}
		if failures[i] == nil && strings.TrimSpace(results[i]) == "" {
			failures[i] = errors.New("模型返回为空")
		}
	}

	var res batchResult
	_, err := e.store.UpdateChapter(book.ID, task.chapNum, func(ch *storage.Chapter, cur *storage.BookProject) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if cur.ParseRevision != book.ParseRevision || task.start < 0 || task.start+len(ids) > len(ch.Blocks) {
			return storage.ErrConflict
		}
		for i, old := range task.blocks {
			blk := &ch.Blocks[task.start+i]
			if blk.ID != old.ID || blk.Type != old.Type || blk.Orig != old.Orig {
				return storage.ErrConflict
			}
			if !reflect.DeepEqual(*blk, old) || blk.Status == "edited" {
				res.skipped++
				continue
			}
			if failures[i] != nil {
				res.failed++
				res.err = failures[i]
				// Keep a usable earlier translation if forced retranslation failed.
				if blk.Status != "done" || strings.TrimSpace(blk.Zh) == "" {
					blk.Status, blk.Error = "error", res.err.Error()
				}
				continue
			}
			blk.Zh, blk.Status, blk.Error = strings.TrimSpace(results[i]), "done", ""
			res.saved++
		}
		if res.skipped == len(ids) {
			return errSuperseded
		}
		if res.saved > 0 {
			cur.MergeGlossary(terms)
		}
		return nil
	})
	if err != nil && !errors.Is(err, errSuperseded) {
		return batchResult{failed: len(ids), err: fmt.Errorf("保存第 %d 章失败: %w", task.chapNum, err), fatal: true}
	}
	return res
}

func (e *Engine) TranslateSingleBlock(ctx context.Context, bookID string, chapNum int, blockID string, parseRevision *string) (*storage.Block, *storage.BookProject, error) {
	book, ch, err := e.store.ChapterSnapshot(bookID, chapNum)
	if err != nil {
		return nil, nil, err
	}
	if parseRevision != nil && *parseRevision != book.ParseRevision {
		return nil, nil, storage.ErrConflict
	}
	for idx, old := range ch.Blocks {
		if old.ID != blockID || !storage.IsTranslatableBlock(old) {
			continue
		}
		settings := e.store.GetSettings()
		if err := ValidateTranslation(settings); err != nil {
			return nil, nil, err
		}
		tr, err := e.translateSingleText(ctx, settings, book, old.Orig, old.Type == "heading", nil)
		if err != nil {
			return nil, nil, err
		}
		var saved storage.Block
		updated, err := e.store.UpdateChapter(bookID, chapNum, func(fresh *storage.Chapter, cur *storage.BookProject) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if cur.ParseRevision != book.ParseRevision || idx >= len(fresh.Blocks) || !reflect.DeepEqual(fresh.Blocks[idx], old) {
				return storage.ErrConflict
			}
			blk := &fresh.Blocks[idx]
			blk.Zh, blk.Status, blk.Error = tr, "done", ""
			saved = *blk
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		return &saved, updated, nil
	}
	return nil, nil, errors.New("未找到可翻译的段落")
}
