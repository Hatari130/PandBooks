package ocr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"bookpress/internal/atomicfile"
	"bookpress/internal/parser"
	"bookpress/internal/storage"
)

const paddleJobURL = "https://paddleocr.aistudio-app.com/api/v2/ocr/jobs"

type layoutBlock struct {
	Label string     `json:"block_label"`
	BBox  [4]float64 `json:"block_bbox"`
	Text  string     `json:"block_content"`
}

type pageResult struct {
	PageNum int
	MD      string
	Blocks  []layoutBlock
}

type ProgressFunc func(msg string)

func RunPaddleOCRBook(
	ctx context.Context,
	pdfPath string,
	bookDir string,
	token string,
	model string,
	existingJobID string,
	bookTitle string,
	onProgress ProgressFunc,
	onJobID func(jobID string),
) ([]storage.Chapter, string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, "", errors.New("请先在右上角「设置」中填入 PaddleOCR AI Studio Token")
	}
	if model == "" {
		model = "PaddleOCR-VL-1.8"
	}

	client := &http.Client{Timeout: 5 * time.Minute}
	jobID := strings.TrimSpace(existingJobID)

	if jobID == "" {
		onProgress("正在上传 PDF 至 PaddleOCR-VL 云端引擎…")
		var err error
		jobID, err = submitPDFJob(ctx, client, pdfPath, token, model)
		if err != nil {
			return nil, "", err
		}
		if onJobID != nil {
			onJobID(jobID)
		}
	}

	onProgress(fmt.Sprintf("云端任务已建立 (%s)，等待版面识别…", jobID))
	jsonlURL, expectedPages, err := pollJob(ctx, client, jobID, token, onProgress)
	if err != nil {
		return nil, "", err
	}

	onProgress("正在下载逐页版面识别结果与原书插图…")
	pages, err := downloadPagesAndImages(ctx, client, jsonlURL, filepath.Join(bookDir, "imgs"), onProgress)
	if err != nil {
		return nil, "", err
	}
	if expectedPages > 0 && len(pages) != expectedPages {
		return nil, "", fmt.Errorf("OCR 页数不完整，预计 %d 页，收到 %d 页", expectedPages, len(pages))
	}
	if len(pages) == 0 {
		return nil, "", errors.New("OCR 返回空白结果")
	}

	onProgress("正在按版面坐标拼接跨页断句并组装章节…")
	chapters, lang := assemblePagesToChapters(pages, bookTitle)
	if len(chapters) == 0 {
		return nil, "", errors.New("未从 OCR 结果提取到有效章节")
	}
	return chapters, lang, nil
}

func submitPDFJob(ctx context.Context, client *http.Client, pdfPath, token, model string) (string, error) {
	f, err := os.Open(pdfPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	pr, pw := io.Pipe()
	defer pr.Close()
	mw := multipart.NewWriter(pw)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, paddleJobURL, pr)
	if err != nil {
		return "", err
	}
	go func() {
		err := mw.WriteField("model", model)
		if err == nil {
			err = mw.WriteField("optionalPayload", `{"useDocOrientationClassify":false,"useDocUnwarping":false,"useChartRecognition":false}`)
		}
		if err == nil {
			var part io.Writer
			part, err = mw.CreateFormFile("file", filepath.Base(pdfPath))
			if err == nil {
				_, err = io.Copy(part, f)
			}
		}
		if err == nil {
			err = mw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	req.Header.Set("Authorization", "bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("上传 OCR 任务失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("OCR 接口返回 %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Data struct {
			JobID string `json:"jobId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Data.JobID == "" {
		return "", fmt.Errorf("解析 OCR 任务 ID 失败: %s", string(body))
	}
	return parsed.Data.JobID, nil
}

// ErrJobGone identifies terminal jobs that cannot be resumed on the next retry.
var ErrJobGone = errors.New("OCR 任务已失效")

type jobResponse struct {
	Data struct {
		State           string
		ErrorMsg        string
		ExtractProgress struct{ TotalPages, ExtractedPages int }
		ResultURL       struct{ JsonURL string }
	}
}

func queryJob(ctx context.Context, client *http.Client, id, token string) (jobResponse, bool, error) {
	var reply jobResponse
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, paddleJobURL+"/"+id, nil)
	if err != nil {
		return reply, false, err
	}
	req.Header.Set("Authorization", "bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return reply, true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		return reply, false, ErrJobGone
	}
	if resp.StatusCode != http.StatusOK {
		return reply, resp.StatusCode == 429 || resp.StatusCode >= 500, fmt.Errorf("查询 OCR 进度失败 (HTTP %d)", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&reply); err != nil {
		return reply, true, fmt.Errorf("解析 OCR 进度失败: %w", err)
	}
	if reply.Data.State == "" {
		return reply, true, errors.New("OCR 进度缺少任务状态")
	}
	return reply, false, nil
}

func pollJob(ctx context.Context, client *http.Client, jobID, token string, onProgress ProgressFunc) (string, int, error) {
	failures := 0
	total := 0
	for {
		st, retry, err := queryJob(ctx, client, jobID, token)
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		if err != nil {
			failures++
			if !retry || failures >= 3 {
				return "", 0, err
			}
		} else {
			failures = 0
			pr := st.Data.ExtractProgress
			if pr.TotalPages > 0 {
				total = pr.TotalPages
			}
			switch st.Data.State {
			case "done":
				if st.Data.ResultURL.JsonURL == "" {
					return "", 0, errors.New("OCR 未提供结果地址")
				}
				return st.Data.ResultURL.JsonURL, total, nil
			case "failed", "canceled", "cancelled":
				return "", 0, fmt.Errorf("%w: %s", ErrJobGone, st.Data.ErrorMsg)
			case "running":
				onProgress(fmt.Sprintf("PaddleOCR-VL 识别中 · %d / %d 页", pr.ExtractedPages, total))
			default:
				onProgress(fmt.Sprintf("PaddleOCR-VL 排队中 (%s)…", st.Data.State))
			}
		}
		select {
		case <-ctx.Done():
			return "", 0, ctx.Err()
		case <-time.After(4 * time.Second):
		}
	}
}

type imgTask struct {
	URL string
	Dst string
}

func downloadPagesAndImages(ctx context.Context, client *http.Client, jsonlURL, imgsDir string, onProgress ProgressFunc) ([]pageResult, error) {
	if err := os.MkdirAll(imgsDir, 0o755); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jsonlURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载 OCR 结果失败 (HTTP %d)", resp.StatusCode)
	}

	var pages []pageResult
	var tasks []imgTask

	scanner := bufio.NewScanner(resp.Body)
	buf := make([]byte, 0, 1024*1024)
	scanner.Buffer(buf, 32*1024*1024)

	pageIdx := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var obj struct {
			Result struct {
				LayoutParsingResults []struct {
					Markdown struct {
						Text   string            `json:"text"`
						Images map[string]string `json:"images"`
					} `json:"markdown"`
					PrunedResult struct {
						ParsingResList []layoutBlock `json:"parsing_res_list"`
					} `json:"prunedResult"`
				} `json:"layoutParsingResults"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return nil, fmt.Errorf("OCR 在第 %d 页附近的数据不完整: %w", pageIdx+1, err)
		}
		if len(obj.Result.LayoutParsingResults) == 0 {
			return nil, fmt.Errorf("OCR 第 %d 页缺少版面数据", pageIdx+1)
		}
		for _, res := range obj.Result.LayoutParsingResults {
			md := res.Markdown.Text
			for imgPath, imgURL := range res.Markdown.Images {
				if imgPath == "" || !strings.Contains(md, imgPath) {
					continue
				}
				base := path.Base(strings.ReplaceAll(imgPath, "\\", "/"))
				newName := fmt.Sprintf("p%04d_%s", pageIdx, base)
				md = strings.ReplaceAll(md, imgPath, "imgs/"+newName)
				tasks = append(tasks, imgTask{URL: imgURL, Dst: filepath.Join(imgsDir, newName)})
			}
			pages = append(pages, pageResult{
				PageNum: pageIdx + 1,
				MD:      md,
				Blocks:  res.PrunedResult.ParsingResList,
			})
			pageIdx++
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取 OCR 页面失败: %w", err)
	}
	if len(tasks) > 0 {
		onProgress(fmt.Sprintf("正在下载 %d 幅原书插图…", len(tasks)))
		if err := downloadImages(ctx, client, tasks); err != nil {
			return nil, err
		}
	}
	return pages, nil
}

func downloadImages(ctx context.Context, client *http.Client, tasks []imgTask) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	work := make(chan imgTask)
	var wg sync.WaitGroup
	for range min(6, len(tasks)) {
		wg.Go(func() {
			for task := range work {
				if err := downloadFileAtomic(ctx, client, task.URL, task.Dst); err != nil {
					stop(fmt.Errorf("下载插图 %s 失败: %w", filepath.Base(task.Dst), err))
					return
				}
			}
		})
	}
dispatch:
	for _, task := range tasks {
		select {
		case <-ctx.Done():
			break dispatch
		case work <- task:
		}
	}
	close(work)
	wg.Wait()
	return context.Cause(ctx)
}

func downloadFileAtomic(ctx context.Context, client *http.Client, url, dst string) error {
	var lastErr error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if resp.StatusCode >= 500 || resp.StatusCode == 429 {
				continue
			}
			return lastErr
		}
		err = atomicfile.Write(dst, func(w io.Writer) error {
			n, err := io.Copy(w, resp.Body)
			if err != nil {
				return err
			}
			if n == 0 {
				return errors.New("插图内容为空")
			}
			return nil
		})
		resp.Body.Close()
		return err
	}
	return lastErr
}

var reChapterHead = regexp.MustCompile(`(?i)^#{1,2}\s*(?:(?:chapter\s+\w+|part\s+\w+|introduction|preface|prologue|epilogue|conclusion|notes)\b|第[一二三四五六七八九十百零〇两0-9]+[章节讲篇部]|序[章言]?|导[论言]|终章|结语)`)

func shouldJoinBlocks(prev, next []layoutBlock) (mode string, tailAnchor string) {
	textLabels := map[string]bool{"text": true, "abstract": true, "content": true}
	skipFirst := map[string]bool{
		"doc_title": true, "paragraph_title": true, "number": true, "footnote": true,
		"header": true, "footer": true, "image": true, "figure": true,
		"table_title": true, "vision_footnote": true, "aside_text": true,
	}

	var lastA *layoutBlock
	for i := range prev {
		b := &prev[i]
		if textLabels[b.Label] && strings.TrimSpace(b.Text) != "" {
			if lastA == nil || b.BBox[3] > lastA.BBox[3] {
				lastA = b
			}
		}
	}
	var firstB *layoutBlock
	for i := range next {
		b := &next[i]
		if !skipFirst[b.Label] && strings.TrimSpace(b.Text) != "" {
			if firstB == nil || b.BBox[1] < firstB.BBox[1] {
				firstB = b
			}
		}
	}
	if lastA == nil || firstB == nil {
		return "", ""
	}
	tail := strings.TrimSpace(lastA.Text)
	head := strings.TrimSpace(firstB.Text)
	if tail == "" || head == "" {
		return "", ""
	}
	terminals := `.!?”’"')]」』…。！？：；`
	lastRune := []rune(tail)[len([]rune(tail))-1]
	if strings.ContainsRune(terminals, lastRune) {
		return "", ""
	}
	tailRunes := []rune(tail)
	anchor := tail
	if len(tailRunes) > 36 {
		anchor = strings.TrimSpace(string(tailRunes[len(tailRunes)-36:]))
	}
	firstHeadRune := []rune(head)[0]
	if strings.HasSuffix(tail, "-") && unicode.IsLower(firstHeadRune) {
		return "dehyphen", anchor
	}
	if unicode.In(lastRune, unicode.Han, unicode.Katakana, unicode.Hiragana) && unicode.In(firstHeadRune, unicode.Han, unicode.Katakana, unicode.Hiragana) {
		return "compact", anchor
	}
	return "space", anchor
}

func assemblePagesToChapters(pages []pageResult, bookTitle string) ([]storage.Chapter, string) {
	type rawChap struct {
		title     string
		startPage int
		endPage   int
		parts     []string
		partPages []int
	}

	var rawChaps []rawChap
	cur := rawChap{title: "正文 · 第一部分", startPage: 1}
	var sample strings.Builder

	for i, pg := range pages {
		cleaned := parser.StripRunningHeaderFooter(pg.MD, bookTitle, cur.title, len(cur.parts) == 0)
		if cleaned == "" {
			continue
		}
		if sample.Len() < 3000 {
			sample.WriteString(cleaned)
		}

		firstLine := strings.TrimSpace(strings.SplitN(cleaned, "\n", 2)[0])
		isNewChap := false
		newTitle := ""
		if reChapterHead.MatchString(firstLine) && len([]rune(firstLine)) < 90 {
			isNewChap = true
			newTitle = strings.TrimSpace(strings.TrimLeft(firstLine, "#"))
		} else if len(cur.parts) >= 25 && strings.HasPrefix(firstLine, "# ") && len([]rune(firstLine)) < 80 {
			isNewChap = true
			newTitle = strings.TrimSpace(strings.TrimPrefix(firstLine, "# "))
		}

		if isNewChap && len(cur.parts) > 0 {
			cur.endPage = pg.PageNum - 1
			rawChaps = append(rawChaps, cur)
			cur = rawChap{title: newTitle, startPage: pg.PageNum}
		} else if len(cur.parts) == 0 {
			cur.startPage = pg.PageNum
			if newTitle != "" {
				cur.title = newTitle
			}
		}

		// Cross-page paragraph splice using layout blocks
		if len(cur.parts) > 0 && i > 0 {
			mode, anchor := shouldJoinBlocks(pages[i-1].Blocks, pg.Blocks)
			prevPart := strings.TrimRight(cur.parts[len(cur.parts)-1], " \t\r\n")
			if mode != "" && anchor != "" && strings.HasSuffix(prevPart, anchor) && !strings.HasPrefix(cleaned, "#") && !strings.HasPrefix(cleaned, "![") {
				if mode == "dehyphen" && strings.HasSuffix(prevPart, "-") {
					cur.parts[len(cur.parts)-1] = prevPart[:len(prevPart)-1] + strings.TrimLeft(cleaned, " \t\r\n")
					continue
				} else if mode == "compact" {
					cur.parts[len(cur.parts)-1] = prevPart + strings.TrimLeft(cleaned, " \t\r\n")
					continue
				} else if mode == "space" {
					cur.parts[len(cur.parts)-1] = prevPart + " " + strings.TrimLeft(cleaned, " \t\r\n")
					continue
				}
			}
		}
		cur.parts = append(cur.parts, cleaned)
		cur.partPages = append(cur.partPages, pg.PageNum)
	}
	if len(cur.parts) > 0 {
		cur.endPage = pages[len(pages)-1].PageNum
		rawChaps = append(rawChaps, cur)
	}

	// Blank pages and cross-page joins mean part indexes are not page numbers.
	// Split only at paragraph boundaries and retain the physical page range.
	if len(rawChaps) == 1 && len(pages) > 35 {
		all := rawChaps[0]
		rawChaps = nil
		for start := 0; start < len(all.parts); {
			first := all.partPages[start]
			end := start + 1
			for end < len(all.parts) && all.partPages[end] < first+20 {
				end++
			}
			last := all.endPage
			if end < len(all.parts) {
				last = all.partPages[end] - 1
			}
			rawChaps = append(rawChaps, rawChap{
				title:     fmt.Sprintf("第 %d 节 (P.%d–%d)", len(rawChaps)+1, first, last),
				startPage: first, endPage: last, parts: all.parts[start:end],
			})
			start = end
		}
	}
	chapters := make([]storage.Chapter, 0, len(rawChaps))
	for idx, rc := range rawChaps {
		md := strings.Join(rc.parts, "\n\n")
		blocks := parser.MarkdownToBlocks(md, idx+1)
		if len(blocks) > 0 && blocks[0].Type == "heading" &&
			strings.EqualFold(strings.TrimSpace(blocks[0].Orig), strings.TrimSpace(rc.title)) {
			blocks = blocks[1:]
		}
		if len(blocks) == 0 {
			continue
		}
		chapters = append(chapters, storage.Chapter{
			Number:    len(chapters) + 1,
			TitleOrig: rc.title,
			StartPage: rc.startPage,
			EndPage:   rc.endPage,
			Blocks:    blocks,
		})
	}

	return chapters, parser.DetectLanguage(sample.String())
}
