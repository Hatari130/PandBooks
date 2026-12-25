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
	jsonlURL, err := pollJob(ctx, client, jobID, token, onProgress)
	if err != nil {
		return nil, "", err
	}

	onProgress("正在下载逐页版面识别结果与原书插图…")
	pages, err := downloadPagesAndImages(ctx, client, jsonlURL, filepath.Join(bookDir, "imgs"), onProgress)
	if err != nil {
		return nil, "", err
	}
	if len(pages) == 0 {
		return nil, "", errors.New("OCR 返回空白结果")
	}

	onProgress("正在按版面坐标拼接跨页断句并组装章节…")
	chapters, lang := assemblePagesToChapters(pages, bookTitle)
	return chapters, lang, nil
}

func submitPDFJob(ctx context.Context, client *http.Client, pdfPath, token, model string) (string, error) {
	f, err := os.Open(pdfPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()
		defer mw.Close()
		_ = mw.WriteField("model", model)
		_ = mw.WriteField("optionalPayload", `{"useDocOrientationClassify":false,"useDocUnwarping":false,"useChartRecognition":false}`)
		part, err := mw.CreateFormFile("file", filepath.Base(pdfPath))
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := io.Copy(part, f); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, paddleJobURL, pr)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("上传 OCR 任务失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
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

func pollJob(ctx context.Context, client *http.Client, jobID, token string, onProgress ProgressFunc) (string, error) {
	pollClient := &http.Client{Timeout: 60 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, paddleJobURL+"/"+jobID, nil)
		req.Header.Set("Authorization", "bearer "+token)

		resp, err := pollClient.Do(req)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var st struct {
					Data struct {
						State           string `json:"state"`
						ErrorMsg        string `json:"errorMsg"`
						ExtractProgress struct {
							TotalPages     int `json:"totalPages"`
							ExtractedPages int `json:"extractedPages"`
						} `json:"extractProgress"`
						ResultURL struct {
							JsonURL string `json:"jsonUrl"`
						} `json:"resultUrl"`
					} `json:"data"`
				}
				if json.Unmarshal(body, &st) == nil {
					switch st.Data.State {
					case "done":
						return st.Data.ResultURL.JsonURL, nil
					case "failed":
						return "", fmt.Errorf("云端 OCR 任务失败: %s", st.Data.ErrorMsg)
					case "running":
						onProgress(fmt.Sprintf("PaddleOCR-VL 识别中：%d / %d 页", st.Data.ExtractProgress.ExtractedPages, st.Data.ExtractProgress.TotalPages))
					default:
						onProgress(fmt.Sprintf("PaddleOCR-VL 排队中 (%s)…", st.Data.State))
					}
				}
			}
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(4 * time.Second):
		}
	}
}

type imgTask struct {
	URL string
	Dst string
}

func downloadPagesAndImages(ctx context.Context, client *http.Client, jsonlURL, imgsDir string, onProgress ProgressFunc) ([]pageResult, error) {
	_ = os.MkdirAll(imgsDir, 0o755)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jsonlURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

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
		if json.Unmarshal([]byte(line), &obj) != nil {
			continue
		}
		for _, res := range obj.Result.LayoutParsingResults {
			md := res.Markdown.Text
			for imgPath, imgURL := range res.Markdown.Images {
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

	if len(tasks) > 0 {
		onProgress(fmt.Sprintf("正在并发下载 %d 幅原书插图…", len(tasks)))
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		imgClient := &http.Client{Timeout: 90 * time.Second}
		for _, t := range tasks {
			wg.Add(1)
			go func(task imgTask) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				downloadFileAtomic(ctx, imgClient, task.URL, task.Dst)
			}(t)
		}
		wg.Wait()
	}

	return pages, nil
}

func downloadFileAtomic(ctx context.Context, client *http.Client, url, dst string) {
	if fi, err := os.Stat(dst); err == nil && fi.Size() > 0 {
		return
	}
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err == nil && resp.StatusCode == http.StatusOK && len(data) > 0 {
			tmp := dst + ".part"
			if os.WriteFile(tmp, data, 0o644) == nil {
				_ = os.Rename(tmp, dst)
			}
			return
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
}

var reChapterHead = regexp.MustCompile(`(?i)^#{1,2}\s*(?:chapter\s+\w+|part\s+\w+|introduction|preface|prologue|epilogue|conclusion|notes|第[一二三四五六七八九十百0-9]+[章节讲篇部]|序[章言]?|导[论言]|终章|结语)\b`)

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
	return "space", anchor
}

func assemblePagesToChapters(pages []pageResult, bookTitle string) ([]storage.Chapter, string) {
	type rawChap struct {
		title     string
		startPage int
		endPage   int
		parts     []string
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
		} else if len(cur.parts) == 0 && newTitle != "" {
			cur.title = newTitle
		}

		// Cross-page paragraph splice using layout blocks
		if len(cur.parts) > 0 && i > 0 {
			mode, anchor := shouldJoinBlocks(pages[i-1].Blocks, pg.Blocks)
			prevPart := strings.TrimRight(cur.parts[len(cur.parts)-1], " \t\r\n")
			if mode != "" && anchor != "" && strings.HasSuffix(prevPart, anchor) {
				if mode == "dehyphen" && strings.HasSuffix(prevPart, "-") {
					cur.parts[len(cur.parts)-1] = prevPart[:len(prevPart)-1] + strings.TrimLeft(cleaned, " \t\r\n")
					continue
				} else if mode == "space" {
					cur.parts[len(cur.parts)-1] = prevPart + " " + strings.TrimLeft(cleaned, " \t\r\n")
					continue
				}
			}
		}
		cur.parts = append(cur.parts, cleaned)
	}
	if len(cur.parts) > 0 {
		cur.endPage = pages[len(pages)-1].PageNum
		rawChaps = append(rawChaps, cur)
	}

	// If book had zero detected chapter headers and > 35 pages, split into ~20-page reading sections
	if len(rawChaps) == 1 && len(rawChaps[0].parts) > 35 {
		allParts := rawChaps[0].parts
		rawChaps = nil
		const chunkSize = 20
		for start := 0; start < len(allParts); start += chunkSize {
			end := start + chunkSize
			if end > len(allParts) {
				end = len(allParts)
			}
			secNum := len(rawChaps) + 1
			rawChaps = append(rawChaps, rawChap{
				title:     fmt.Sprintf("第 %d 节 (P.%d–%d)", secNum, start+1, end),
				startPage: start + 1,
				endPage:   end,
				parts:     allParts[start:end],
			})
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
