package parser

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"bookpress/internal/atomicfile"
)

// EPUB paths use URL semantics inside the ZIP. Only generated file names
// are written to disk. A map is shared across every chapter of one parse.
type epubArchive struct {
	files   map[string]*zip.File
	images  map[string]string
	imgsDir string
}

func newEPUBArchive(zr *zip.Reader, dir string) *epubArchive {
	a := &epubArchive{
		files:   make(map[string]*zip.File, len(zr.File)),
		images:  make(map[string]string),
		imgsDir: filepath.Join(dir, "imgs"),
	}
	for _, f := range zr.File {
		a.files[path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))] = f
	}
	return a
}

// Prefer decoded paths but also accept archives storing literal percent escapes.
func (a *epubArchive) resolve(dir, href string) string {
	href, _, _ = strings.Cut(href, "#")
	href, _, _ = strings.Cut(href, "?")
	href = strings.ReplaceAll(href, "\\", "/")
	if decoded, err := url.PathUnescape(href); err == nil {
		if name := path.Join(dir, decoded); a.files[name] != nil {
			return name
		}
	}
	return path.Join(dir, href)
}

func (a *epubArchive) open(name string) (io.ReadCloser, error) {
	f := a.files[path.Clean(name)]
	if f == nil {
		return nil, os.ErrNotExist
	}
	return f.Open()
}

func (a *epubArchive) read(name string) ([]byte, error) {
	rc, err := a.open(name)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// Stream pictures to the staging directory. ZIP checksum errors, empty files
// and short writes must prevent publication of an incomplete manuscript.
func (a *epubArchive) extract(src, dst string) error {
	rc, err := a.open(src)
	if err != nil {
		return err
	}
	defer rc.Close()
	return atomicfile.Write(dst, func(w io.Writer) error {
		n, err := io.Copy(w, rc)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("图片为空")
		}
		return nil
	})
}

var reImageExt = regexp.MustCompile(`^\.[a-zA-Z0-9]{1,10}$`)

func (a *epubArchive) image(dir, rel string) (string, error) {
	if rel == "" || strings.HasPrefix(rel, "#") || strings.HasPrefix(rel, "//") {
		return "", nil
	}
	if u, err := url.Parse(rel); err == nil && u.IsAbs() {
		return "", nil
	}
	full := a.resolve(dir, rel)
	if name, ok := a.images[full]; ok {
		return name, nil
	}
	ext := strings.ToLower(path.Ext(full))
	if !reImageExt.MatchString(ext) {
		ext = ".img"
	}
	name := fmt.Sprintf("image-%04d%s", len(a.images)+1, ext)
	if err := a.extract(full, filepath.Join(a.imgsDir, name)); err != nil {
		return "", fmt.Errorf("提取 EPUB 插图 %q 失败: %w", full, err)
	}
	a.images[full] = name
	return name, nil
}

func (a *epubArchive) readSpine(arcPath string) (string, error) {
	raw, err := a.read(arcPath)
	if err != nil {
		return "", fmt.Errorf("读取 EPUB 正文 %q 失败: %w", arcPath, err)
	}
	tree, err := parseXMLTree(raw)
	if err != nil {
		return "", fmt.Errorf("解析 EPUB 正文 %q 失败: %w", arcPath, err)
	}
	dir := path.Dir(arcPath)
	md := xhtmlToMarkdown(tree, func(rel string) string {
		if err != nil {
			return ""
		}
		var name string
		name, err = a.image(dir, rel)
		return name
	})
	return md, err
}
