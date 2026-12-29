package exporter

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"bookpress/internal/atomicfile"
	"bookpress/internal/storage"
)

// A publication uses one consistent manuscript. Compression and image reads
// happen after the storage lock is released, so translation can keep saving.
type publication struct {
	book                 *storage.BookProject
	chapters             []storage.Chapter
	dir, title, filename string
	bilingual, markdown  bool
	original             bool
}

func prepare(store *storage.Store, id string, bilingual, markdown bool) (*publication, error) {
	book, chapters, err := store.Snapshot(id)
	if err != nil {
		return nil, err
	}
	if len(chapters) == 0 {
		return nil, errors.New("书籍尚无可导出的章节")
	}
	title := strings.TrimSpace(book.TitleZh)
	if title == "" {
		title = book.TitleOrig
	}
	suffix := ".epub"
	if markdown {
		suffix = "_zh_md.zip"
		if bilingual {
			suffix = "_bilingual_md.zip"
		}
	} else if bilingual {
		title += "（双语对照版）"
	}
	return &publication{book: book, chapters: chapters, dir: store.BookDir(id), title: title,
		filename: sanitizeFileName(title) + suffix, bilingual: bilingual, markdown: markdown}, nil
}

func (p *publication) write(store *storage.Store, out io.Writer) error {
	ar := &archive{writer: zip.NewWriter(out)}
	var err error
	if p.markdown {
		err = p.markdownFiles(ar)
	} else {
		err = p.epubFiles(ar)
	}
	if err != nil {
		return err
	}
	if ar.err != nil {
		return ar.err
	}
	if err := ar.writer.Close(); err != nil {
		return err
	}
	// A reparse may have replaced image assets during compression.
	current, err := store.GetBook(p.book.ID)
	if err != nil {
		return err
	}
	if current.ParseRevision != p.book.ParseRevision {
		return storage.ErrConflict
	}
	return nil
}

func buildBytes(store *storage.Store, bookID string, bilingual, markdown bool) ([]byte, string, error) {
	p, err := prepare(store, bookID, bilingual, markdown)
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	if err := p.write(store, &buf); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), p.filename, nil
}

// ExportFile writes to a sibling temporary file. A missing chapter/image,
// compression error or disk failure leaves the last successful export intact.
func ExportFile(store *storage.Store, bookID string, bilingual, markdown bool) (path string, size int64, err error) {
	p, err := prepare(store, bookID, bilingual, markdown)
	if err != nil {
		return "", 0, err
	}
	return p.save(store)
}

// A reader edition always includes the corrected original, even in a book
// that already has translations. prepare returned a private snapshot.
func ExportOriginalFile(store *storage.Store, bookID string, markdown bool) (string, int64, error) {
	p, err := prepare(store, bookID, false, markdown)
	if err != nil {
		return "", 0, err
	}
	p.original = true
	p.title = p.book.TitleOrig
	p.filename = sanitizeFileName(p.title) + "（重排版）.epub"
	if markdown {
		p.filename = sanitizeFileName(p.title) + "_original_md.zip"
	}
	p.book.Glossary = nil
	for i := range p.chapters {
		ch := &p.chapters[i]
		ch.TitleZh = ""
		for j := range ch.Blocks {
			ch.Blocks[j].Zh = ""
			ch.Blocks[j].CaptionZh = ""
		}
	}
	return p.save(store)
}

func (p *publication) save(store *storage.Store) (path string, size int64, err error) {
	path = filepath.Join(store.ExportsDir(), p.filename)
	err = atomicfile.Write(path, func(out io.Writer) error {
		dst := &countWriter{w: out}
		if err := p.write(store, dst); err != nil {
			return err
		}
		size = dst.n
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	return path, size, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(data []byte) (int, error) {
	n, err := c.w.Write(data)
	c.n += int64(n)
	return n, err
}

// Stop at the first ZIP error, including a failed final flush of the previous entry.
type archive struct {
	writer *zip.Writer
	err    error
}

func (a *archive) add(name string, data []byte) {
	if a.err != nil {
		return
	}
	w, err := a.writer.Create(name)
	if err == nil {
		_, err = w.Write(data)
	}
	if err != nil {
		a.err = fmt.Errorf("写入 %s 失败: %w", name, err)
	}
}

// Already-compressed illustrations go straight from disk to the ZIP stream.
func (a *archive) image(dir, name, prefix string) (string, error) {
	if a.err != nil {
		return "", a.err
	}
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." || strings.ContainsAny(name, "\\/") {
		return "", fmt.Errorf("无效的插图文件名 %q", name)
	}
	src, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("无法读取插图 %s: %w", name, err)
	}
	defer src.Close()
	r := bufio.NewReader(src)
	header, err := r.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if len(header) == 0 {
		return "", fmt.Errorf("插图 %s 为空", name)
	}
	media := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if media == "" {
		media = http.DetectContentType(header)
	}
	w, err := a.writer.CreateHeader(&zip.FileHeader{Name: prefix + name, Method: zip.Store})
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(w, r); err != nil {
		return "", fmt.Errorf("写入插图 %s 失败: %w", name, err)
	}
	return media, nil
}
