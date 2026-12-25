package parser

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"bookpress/internal/storage"
)

var htmlEntities = map[string]string{
	"nbsp":   "\u00A0",
	"ndash":  "–",
	"mdash":  "—",
	"lsquo":  "‘",
	"rsquo":  "’",
	"ldquo":  "“",
	"rdquo":  "”",
	"hellip": "…",
	"copy":   "©",
	"reg":    "®",
	"trade":  "™",
	"times":  "×",
	"middot": "·",
	"bull":   "•",
	"laquo":  "«",
	"raquo":  "»",
}

type EPUBMetadata struct {
	Title    string
	Author   string
	Language string
	HasCover bool
}

type tocItem struct {
	Href  string // normalized archive path without #fragment
	Title string
}

func newPermissiveDecoder(data []byte) *xml.Decoder {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.Entity = htmlEntities
	return dec
}

var (
	reSpaces      = regexp.MustCompile(`[\s　]+`)
	reMdDecor     = regexp.MustCompile(`[*_` + "`" + `]+`)
	reNormCompact = regexp.MustCompile(`[\s　*_` + "`" + `「」『』""''（）()・:：\-–—]+`)
)

func collapseSpaces(s string) string {
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
}

func cleanTitleText(s string) string {
	s = reMdDecor.ReplaceAllString(s, "")
	return collapseSpaces(s)
}

func normForCompare(s string) string {
	return strings.ToLower(reNormCompact.ReplaceAllString(s, ""))
}

func isFrontOrNavTitle(title string) bool {
	c := normForCompare(title)
	switch c {
	case "cover", "表紙", "カバー", "目次", "contents", "tableofcontents", "toc",
		"扉", "中扉", "口絵", "titlepage", "halftitle", "frontispiece", "navigation":
		return true
	}
	return false
}

func isStopMatterTitle(title string) bool {
	c := normForCompare(title)
	switch c {
	case "奥付", "colophon", "copyright", "底本", "電子書籍版について", "ご注意", "caution", "広告", "案内":
		return true
	}
	return strings.Contains(c, "奥付") || strings.Contains(c, "colophon")
}

func isSkipHref(arcPath string) bool {
	base := strings.ToLower(path.Base(arcPath))
	skipPats := []string{
		"cover", "colophon", "caution", "nav", "toc", "titlepage",
		"kuchie", "tobira", "fmatter", "bmatter", "okuduke", "copyright", "ad-", "-ad",
	}
	for _, pat := range skipPats {
		if strings.Contains(base, pat) {
			return true
		}
	}
	return false
}

func isStopHref(arcPath string) bool {
	base := strings.ToLower(path.Base(arcPath))
	for _, pat := range []string{"colophon", "caution", "okuduke", "bmatter", "ad-", "backcover"} {
		if strings.Contains(base, pat) {
			return true
		}
	}
	return false
}

func ParseEPUBFile(epubPath, bookDir string) (EPUBMetadata, []storage.Chapter, error) {
	zr, err := zip.OpenReader(epubPath)
	if err != nil {
		return EPUBMetadata{}, nil, fmt.Errorf("打开 EPUB 失败: %w", err)
	}
	defer zr.Close()

	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))] = f
	}

	readZip := func(name string) ([]byte, error) {
		f, ok := files[path.Clean(name)]
		if !ok {
			return nil, os.ErrNotExist
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}

	// 1. Locate OPF via META-INF/container.xml
	opfPath := ""
	if raw, err := readZip("META-INF/container.xml"); err == nil {
		dec := newPermissiveDecoder(raw)
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "rootfile" {
				for _, a := range se.Attr {
					if a.Name.Local == "full-path" && a.Value != "" {
						opfPath = a.Value
						break
					}
				}
			}
		}
	}
	if opfPath == "" {
		for name := range files {
			if strings.HasSuffix(strings.ToLower(name), ".opf") {
				opfPath = name
				break
			}
		}
	}
	if opfPath == "" {
		return EPUBMetadata{}, nil, fmt.Errorf("EPUB 内未找到 OPF 清单文件")
	}

	opfDir := path.Dir(opfPath)
	if opfDir == "." {
		opfDir = ""
	}
	opfRaw, err := readZip(opfPath)
	if err != nil {
		return EPUBMetadata{}, nil, err
	}

	type manifestItem struct {
		ID         string
		Href       string
		MediaType  string
		Properties string
	}

	manifest := map[string]manifestItem{}
	var spineIDs []string
	var meta EPUBMetadata
	coverMetaID := ""

	dec := newPermissiveDecoder(opfRaw)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "title":
			var t string
			_ = dec.DecodeElement(&t, &se)
			if meta.Title == "" && strings.TrimSpace(t) != "" {
				meta.Title = collapseSpaces(t)
			}
		case "creator":
			var c string
			_ = dec.DecodeElement(&c, &se)
			if meta.Author == "" && strings.TrimSpace(c) != "" {
				meta.Author = collapseSpaces(c)
			}
		case "language":
			var l string
			_ = dec.DecodeElement(&l, &se)
			if meta.Language == "" && strings.TrimSpace(l) != "" {
				meta.Language = strings.TrimSpace(l)
			}
		case "meta":
			var nameAttr, contentAttr string
			for _, a := range se.Attr {
				if a.Name.Local == "name" {
					nameAttr = a.Value
				} else if a.Name.Local == "content" {
					contentAttr = a.Value
				}
			}
			if strings.EqualFold(nameAttr, "cover") && contentAttr != "" {
				coverMetaID = contentAttr
			}
		case "item":
			var it manifestItem
			for _, a := range se.Attr {
				switch a.Name.Local {
				case "id":
					it.ID = a.Value
				case "href":
					it.Href = a.Value
				case "media-type":
					it.MediaType = a.Value
				case "properties":
					it.Properties = a.Value
				}
			}
			if it.ID != "" {
				manifest[it.ID] = it
			}
		case "itemref":
			for _, a := range se.Attr {
				if a.Name.Local == "idref" && a.Value != "" {
					spineIDs = append(spineIDs, a.Value)
				}
			}
		}
	}

	imgsDir := filepath.Join(bookDir, "imgs")
	_ = os.MkdirAll(imgsDir, 0o755)

	// 2. Extract cover image
	var coverHref string
	for _, it := range manifest {
		if strings.Contains(it.Properties, "cover-image") {
			coverHref = it.Href
			break
		}
	}
	if coverHref == "" && coverMetaID != "" {
		if it, ok := manifest[coverMetaID]; ok {
			coverHref = it.Href
		}
	}
	if coverHref != "" {
		fullCover := path.Clean(path.Join(opfDir, coverHref))
		if raw, err := readZip(fullCover); err == nil && len(raw) > 0 {
			_ = os.WriteFile(filepath.Join(bookDir, "cover.img"), raw, 0o644)
			meta.HasCover = true
		}
	}

	// 3. Parse ordered TOC entries (EPUB 3 <nav epub:type="toc"> preferred, fallback to toc.ncx)
	var tocList []tocItem
	for _, it := range manifest {
		if strings.Contains(" "+it.Properties+" ", " nav ") {
			navFull := path.Clean(path.Join(opfDir, it.Href))
			if raw, err := readZip(navFull); err == nil {
				tocList = parseNavTOC(raw, path.Dir(navFull))
			}
			if len(tocList) > 0 {
				break
			}
		}
	}
	if len(tocList) == 0 {
		for _, it := range manifest {
			if it.MediaType == "application/x-dtbncx+xml" {
				ncxFull := path.Clean(path.Join(opfDir, it.Href))
				if raw, err := readZip(ncxFull); err == nil {
					tocList = parseNCXTOC(raw, path.Dir(ncxFull))
				}
				if len(tocList) > 0 {
					break
				}
			}
		}
	}

	// Map normalized href -> TOC title (excluding front/nav items; tracking stop markers separately)
	tocTitleByHref := map[string]string{}
	stopHrefSet := map[string]bool{}
	realTOCCount := 0
	for _, entry := range tocList {
		t := cleanTitleText(entry.Title)
		if t == "" || entry.Href == "" {
			continue
		}
		if isStopMatterTitle(t) {
			stopHrefSet[entry.Href] = true
			continue
		}
		if isFrontOrNavTitle(t) {
			continue
		}
		if _, exists := tocTitleByHref[entry.Href]; !exists {
			tocTitleByHref[entry.Href] = t
			realTOCCount++
		}
	}

	// Resolve spine HTML paths in exact reading order
	var spinePaths []string
	for _, idref := range spineIDs {
		it, ok := manifest[idref]
		if !ok || !strings.Contains(it.MediaType, "html") {
			continue
		}
		spinePaths = append(spinePaths, path.Clean(path.Join(opfDir, it.Href)))
	}

	var chapters []storage.Chapter
	var sampleBuf strings.Builder

	// Helper to append extracted blocks into a chapter, deduplicating repeated chapter heading
	appendBlocksToChapter := func(ch *storage.Chapter, md string) {
		if strings.TrimSpace(md) == "" {
			return
		}
		if sampleBuf.Len() < 3000 {
			sampleBuf.WriteString(md)
		}
		blks := MarkdownToBlocks(md, ch.Number)
		if len(blks) == 0 {
			return
		}
		// Strip opening heading if it duplicates the chapter title
		if blks[0].Type == "heading" && normForCompare(blks[0].Orig) == normForCompare(ch.TitleOrig) {
			blks = blks[1:]
		}
		for _, b := range blks {
			b.ID = fmt.Sprintf("c%d-b%d", ch.Number, len(ch.Blocks)+1)
			ch.Blocks = append(ch.Blocks, b)
		}
	}

	if realTOCCount >= 2 {
		// === Mode A: True TOC-Driven Spine Grouping ===
		// Each real TOC entry opens a chapter; all following spine XHTMLs (body files,
		// sub-sections, illustrations) merge into it until the next TOC entry or colophon.
		var cur *storage.Chapter
		started := false
		stopped := false

		flushCur := func() {
			if cur == nil {
				return
			}
			// Keep chapter if it has at least one translatable block or image
			hasContent := false
			for _, b := range cur.Blocks {
				if storage.IsTranslatableBlock(b) || b.Type == "image" {
					hasContent = true
					break
				}
			}
			if hasContent {
				cur.Number = len(chapters) + 1
				for i := range cur.Blocks {
					cur.Blocks[i].ID = fmt.Sprintf("c%d-b%d", cur.Number, i+1)
				}
				chapters = append(chapters, *cur)
			}
			cur = nil
		}

		for _, arcPath := range spinePaths {
			if stopped {
				break
			}
			if stopHrefSet[arcPath] || isStopHref(arcPath) {
				if started {
					flushCur()
					stopped = true
				}
				continue
			}

			tocTitle, isTOCHead := tocTitleByHref[arcPath]
			if !started && !isTOCHead {
				// Skip frontispiece / cover / titlepage / toc before first real chapter
				continue
			}
			if isSkipHref(arcPath) && !isTOCHead {
				continue
			}

			if isTOCHead {
				flushCur()
				started = true
				cur = &storage.Chapter{
					Number:    len(chapters) + 1,
					TitleOrig: tocTitle,
				}
			}

			rawXHTML, err := readZip(arcPath)
			if err != nil {
				continue
			}
			md := xhtmlToMarkdown(rawXHTML, path.Dir(arcPath), readZip, imgsDir)
			if cur != nil {
				appendBlocksToChapter(cur, md)
			}
		}
		flushCur()
	} else {
		// === Mode B: Fallback when EPUB lacks a real TOC ===
		for _, arcPath := range spinePaths {
			if isSkipHref(arcPath) {
				continue
			}
			rawXHTML, err := readZip(arcPath)
			if err != nil {
				continue
			}
			md := xhtmlToMarkdown(rawXHTML, path.Dir(arcPath), readZip, imgsDir)
			if strings.TrimSpace(md) == "" {
				continue
			}
			chapNum := len(chapters) + 1
			blks := MarkdownToBlocks(md, chapNum)
			transCount := 0
			for _, b := range blks {
				if storage.IsTranslatableBlock(b) {
					transCount++
				}
			}
			if transCount == 0 {
				continue
			}

			title := tocTitleByHref[arcPath]
			if title == "" && len(blks) > 0 && blks[0].Type == "heading" {
				title = cleanTitleText(blks[0].Orig)
				blks = blks[1:]
			}
			if title == "" {
				title = fmt.Sprintf("Chapter %d", chapNum)
			}
			if sampleBuf.Len() < 3000 {
				sampleBuf.WriteString(md)
			}
			for i := range blks {
				blks[i].ID = fmt.Sprintf("c%d-b%d", chapNum, i+1)
			}
			chapters = append(chapters, storage.Chapter{
				Number:    chapNum,
				TitleOrig: title,
				Blocks:    blks,
			})
		}
	}

	lang := strings.ToLower(strings.TrimSpace(meta.Language))
	if strings.HasPrefix(lang, "ja") {
		meta.Language = "ja"
	} else if strings.HasPrefix(lang, "en") {
		meta.Language = "en"
	} else {
		meta.Language = DetectLanguage(sampleBuf.String())
	}

	return meta, chapters, nil
}

// parseNavTOC parses ONLY the <nav epub:type="toc"> tree (ignoring landmarks/page-list).
func parseNavTOC(raw []byte, navDir string) []tocItem {
	tree := parseXMLTree(raw)
	var tocNav *domNode
	var findTOCNav func(n *domNode)
	findTOCNav = func(n *domNode) {
		if tocNav != nil {
			return
		}
		if n.Tag == "nav" {
			etype := strings.ToLower(n.Attrs["type"])
			id := strings.ToLower(n.Attrs["id"])
			if etype == "toc" || id == "toc" {
				tocNav = n
				return
			}
		}
		for _, c := range n.Children {
			findTOCNav(c)
		}
	}
	findTOCNav(tree)
	if tocNav == nil {
		// Fallback to first <nav>
		var findFirstNav func(n *domNode)
		findFirstNav = func(n *domNode) {
			if tocNav != nil {
				return
			}
			if n.Tag == "nav" {
				tocNav = n
				return
			}
			for _, c := range n.Children {
				findFirstNav(c)
			}
		}
		findFirstNav(tree)
	}
	if tocNav == nil {
		return nil
	}

	var out []tocItem
	var walk func(n *domNode)
	walk = func(n *domNode) {
		if n.Tag == "a" && n.Attrs["href"] != "" {
			href := strings.Split(n.Attrs["href"], "#")[0]
			txt := cleanTitleText(collectPlainText(n))
			if href != "" && txt != "" {
				out = append(out, tocItem{
					Href:  path.Clean(path.Join(navDir, href)),
					Title: txt,
				})
			}
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(tocNav)
	return out
}

func parseNCXTOC(raw []byte, ncxDir string) []tocItem {
	dec := newPermissiveDecoder(raw)
	var out []tocItem
	var curText string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok {
			switch se.Name.Local {
			case "text":
				curText = cleanTitleText(readElementText(dec, se))
			case "content":
				for _, a := range se.Attr {
					if a.Name.Local == "src" && a.Value != "" && curText != "" {
						src := strings.Split(a.Value, "#")[0]
						out = append(out, tocItem{
							Href:  path.Clean(path.Join(ncxDir, src)),
							Title: curText,
						})
						curText = ""
					}
				}
			}
		}
	}
	return out
}

func collectPlainText(n *domNode) string {
	if n.Tag == "#text" {
		return n.Text
	}
	if n.Tag == "rt" || n.Tag == "rp" || n.Tag == "script" || n.Tag == "style" {
		return ""
	}
	var b strings.Builder
	for _, c := range n.Children {
		b.WriteString(collectPlainText(c))
	}
	return b.String()
}

func readElementText(dec *xml.Decoder, start xml.StartElement) string {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			b.Write([]byte(t))
		}
	}
	return b.String()
}

type domNode struct {
	Tag      string
	Attrs    map[string]string
	Text     string
	Children []*domNode
}

func parseXMLTree(raw []byte) *domNode {
	dec := newPermissiveDecoder(raw)
	root := &domNode{Tag: "root"}
	stack := []*domNode{root}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			node := &domNode{Tag: strings.ToLower(t.Name.Local), Attrs: attrs}
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, node)
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			txt := string(t)
			if txt != "" {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, &domNode{Tag: "#text", Text: txt})
			}
		}
	}
	return root
}

func findBody(n *domNode) *domNode {
	if n.Tag == "body" {
		return n
	}
	for _, c := range n.Children {
		if found := findBody(c); found != nil {
			return found
		}
	}
	return nil
}

func xhtmlToMarkdown(raw []byte, xhtmlDir string, readZip func(string) ([]byte, error), imgsDir string) string {
	tree := parseXMLTree(raw)
	body := findBody(tree)
	if body == nil {
		body = tree
	}

	saveImg := func(rel string) string {
		if rel == "" || strings.HasPrefix(rel, "data:") || strings.HasPrefix(rel, "http") {
			return ""
		}
		full := path.Clean(path.Join(xhtmlDir, strings.Split(rel, "#")[0]))
		base := path.Base(full)
		if data, err := readZip(full); err == nil && len(data) > 0 {
			dst := filepath.Join(imgsDir, base)
			if _, err := os.Stat(dst); os.IsNotExist(err) {
				_ = os.WriteFile(dst, data, 0o644)
			}
			return base
		}
		return ""
	}

	var renderInline func(n *domNode) string
	renderInline = func(n *domNode) string {
		if n.Tag == "#text" {
			return n.Text
		}
		switch n.Tag {
		case "rt", "rp", "script", "style":
			return ""
		case "br":
			return "\n"
		case "img", "image":
			src := n.Attrs["src"]
			if src == "" {
				src = n.Attrs["href"]
			}
			cls := n.Attrs["class"]
			if strings.Contains(cls, "gaiji") {
				return ""
			}
			if name := saveImg(src); name != "" {
				return fmt.Sprintf("\n\n![](imgs/%s)\n\n", name)
			}
			return ""
		}

		var b strings.Builder
		for _, c := range n.Children {
			b.WriteString(renderInline(c))
		}
		inner := b.String()
		cls := n.Attrs["class"]
		switch {
		case n.Tag == "sup":
			t := strings.TrimSpace(inner)
			if t != "" {
				return "<sup>" + t + "</sup>"
			}
			return ""
		case n.Tag == "em" || n.Tag == "i" || strings.Contains(cls, "italic"):
			t := strings.TrimSpace(inner)
			if t != "" {
				return "*" + t + "*"
			}
			return inner
		case n.Tag == "strong" || n.Tag == "b" || strings.Contains(cls, "bold") || strings.Contains(cls, "em-sesame"):
			t := strings.TrimSpace(inner)
			if t != "" {
				return "**" + t + "**"
			}
			return inner
		}
		return inner
	}

	blockTags := map[string]bool{
		"p": true, "div": true, "section": true, "article": true, "main": true,
		"aside": true, "figure": true, "blockquote": true, "ul": true, "ol": true,
		"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "svg": true,
	}

	var out []string
	var walk func(n *domNode)
	walk = func(n *domNode) {
		switch n.Tag {
		case "script", "style", "head":
			return
		case "h1", "h2", "h3", "h4", "h5", "h6":
			lvl := int(n.Tag[1] - '0')
			if lvl > 4 {
				lvl = 4
			}
			// Headings in EPUB often wrap bold spans; emit clean plain heading text without redundant **...**
			t := cleanTitleText(collectPlainText(n))
			if t != "" {
				out = append(out, strings.Repeat("#", lvl)+" "+t)
			} else {
				// Heading might wrap an image-only title graphic
				imgOnly := strings.TrimSpace(renderInline(n))
				if imgOnly != "" {
					out = append(out, imgOnly)
				}
			}
		case "p":
			t := strings.TrimSpace(renderInline(n))
			if t != "" {
				out = append(out, t)
			}
		case "blockquote":
			t := strings.TrimSpace(renderInline(n))
			if t != "" {
				lines := strings.Split(t, "\n")
				for i := range lines {
					lines[i] = "> " + strings.TrimSpace(lines[i])
				}
				out = append(out, strings.Join(lines, "\n"))
			}
		case "ul", "ol":
			idx := 0
			for _, li := range n.Children {
				if li.Tag == "li" {
					idx++
					t := strings.TrimSpace(renderInline(li))
					if t != "" {
						if n.Tag == "ol" {
							out = append(out, fmt.Sprintf("%d. %s", idx, t))
						} else {
							out = append(out, "- "+t)
						}
					}
				}
			}
		default:
			hasBlock := false
			for _, c := range n.Children {
				if blockTags[c.Tag] {
					hasBlock = true
					break
				}
			}
			if hasBlock {
				for _, c := range n.Children {
					walk(c)
				}
			} else {
				t := strings.TrimSpace(renderInline(n))
				if t != "" {
					out = append(out, t)
				}
			}
		}
	}

	walk(body)
	return strings.Join(out, "\n\n")
}
