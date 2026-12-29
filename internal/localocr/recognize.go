// Package localocr recognizes rendered book pages without sending data off-device.
package localocr

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type Word struct {
	X    float32 `json:"x"`
	Y    float32 `json:"y"`
	W    float32 `json:"w"`
	H    float32 `json:"h"`
	Text string  `json:"text"`
}

type Page struct {
	Width    int      `json:"width"`
	Height   int      `json:"height"`
	Language string   `json:"language"`
	Lines    [][]Word `json:"lines"`
}

var ErrUnavailable = errors.New("没有可用的 Windows 识别语言，请在系统语言设置中安装简体中文的光学字符识别组件，或手动选择云端 OCR")

const MaxPixels = 8 << 20
const MaxSide = 4096

// One page at a time bounds memory use on large scanned volumes. The client
// supplies a tightly packed Gray8 image and keeps only the returned text boxes.
var slot = make(chan struct{}, 1)

func Recognize(ctx context.Context, gray []byte, width, height int, language string) (*Page, error) {
	if width < 1 || height < 1 || width > MaxSide || height > MaxSide || width*height > MaxPixels || len(gray) != width*height {
		return nil, fmt.Errorf("无效的扫描页尺寸 %d × %d", width, height)
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return recognizePage(ctx, gray, width, height, language)
}
