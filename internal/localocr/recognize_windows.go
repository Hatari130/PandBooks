package localocr

import (
	"context"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

func engines() (*object, error) {
	return factory("Windows.Media.Ocr.OcrEngine", "{5BFFA85A-3384-3540-9940-699120D428A8}")
}

func Languages() ([]string, error) {
	done, err := apartment()
	if err != nil {
		return nil, err
	}
	defer done()
	engine, err := engines()
	if err != nil {
		return nil, err
	}
	defer engine.release()
	langs, err := engine.get(7)
	if err != nil {
		return nil, err
	}
	defer langs.release()
	var tags []string
	err = langs.each(func(lang *object) error {
		tag, err := lang.text(6)
		if err == nil {
			tags = append(tags, tag)
		}
		return err
	})
	return tags, err
}

func openEngine(engine *object, language string) (*object, string, error) {
	view, err := engine.get(7) // AvailableRecognizerLanguages
	if err != nil {
		return nil, "", err
	}
	defer view.release()
	var selected *object
	var tag string
	err = view.each(func(lang *object) error {
		if selected != nil {
			return nil
		}
		id, err := lang.text(6)
		if err != nil {
			return err
		}
		if !strings.EqualFold(id, language) && !(language == "" && strings.HasPrefix(id, "zh")) {
			return nil
		}
		selected, err = engine.get(9, uintptr(unsafe.Pointer(lang))) // TryCreateFromLanguage
		tag = id
		return err
	})
	if err != nil {
		selected.release()
		return nil, "", err
	}
	if selected == nil {
		return nil, "", ErrUnavailable
	}
	return selected, tag, nil
}

func makeBitmap(gray []byte, w, h int) (*object, error) {
	// CreateFromByteArray makes an owned WinRT buffer. CreateCopyFromBuffer
	// copies Gray8 pixels into a SoftwareBitmap independent of Go memory.
	buffers, err := factory("Windows.Security.Cryptography.CryptographicBuffer", "{320B7E22-3CB0-4CDF-8663-1D28910065EB}")
	if err != nil {
		return nil, err
	}
	defer buffers.release()
	buffer, err := buffers.get(9, uintptr(len(gray)), uintptr(unsafe.Pointer(&gray[0])))
	if err != nil {
		return nil, err
	}
	defer buffer.release()
	bitmaps, err := factory("Windows.Graphics.Imaging.SoftwareBitmap", "{DF0385DB-672F-4A9D-806E-C2442F343E86}")
	if err != nil {
		return nil, err
	}
	defer bitmaps.release()
	return bitmaps.get(9, uintptr(unsafe.Pointer(buffer)), 62, uintptr(w), uintptr(h))
}

func recognizePage(ctx context.Context, gray []byte, width, height int, language string) (*Page, error) {
	done, err := apartment()
	if err != nil {
		return nil, err
	}
	defer done()
	eng, err := engines()
	if err != nil {
		return nil, err
	}
	defer eng.release()
	limit, err := eng.number(6)
	if err != nil {
		return nil, err
	}
	if max(width, height) > int(limit) {
		return nil, fmt.Errorf("系统 OCR 的最大边长为 %d 像素", limit)
	}
	engine, tag, err := openEngine(eng, language)
	if err != nil {
		return nil, err
	}
	defer engine.release()
	bitmap, err := makeBitmap(gray, width, height)
	if err != nil {
		return nil, err
	}
	defer bitmap.release()
	op, err := engine.get(6, uintptr(unsafe.Pointer(bitmap)))
	if err != nil {
		return nil, err
	}
	defer op.release()
	result, err := op.await(ctx)
	if err != nil {
		return nil, err
	}
	defer result.release()
	lines, err := result.get(6)
	if err != nil {
		return nil, err
	}
	defer lines.release()
	page := &Page{Width: width, Height: height, Language: tag, Lines: make([][]Word, 0)}
	err = lines.each(func(line *object) error {
		words, err := line.get(6)
		if err != nil {
			return err
		}
		defer words.release()
		var row []Word
		err = words.each(func(word *object) error {
			var rect [4]float32
			hr, _, _ := syscall.SyscallN(word.slots[6], uintptr(unsafe.Pointer(word)), uintptr(unsafe.Pointer(&rect)))
			if err := check(hr); err != nil {
				return err
			}
			text, err := word.text(7)
			if err != nil {
				return err
			}
			if text != "" {
				row = append(row, Word{rect[0], rect[1], rect[2], rect[3], text})
			}
			return nil
		})
		if len(row) > 0 {
			page.Lines = append(page.Lines, row)
		}
		return err
	})
	return page, err
}
