//go:build !windows

package localocr

import "context"

func recognizePage(context.Context, []byte, int, int, string) (*Page, error) {
	return nil, ErrUnavailable
}
func Languages() ([]string, error) { return nil, ErrUnavailable }
