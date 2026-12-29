package translator

import (
	"errors"
	"io"
	"strings"
	"testing"
)

type brokenResponse struct{}

func (brokenResponse) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestStreamRequiresCompleteResponse(t *testing.T) {
	const draft = "data: {\"choices\":[{\"delta\":{\"content\":\"draft\"}}]}\n\n"
	for _, tc := range []struct {
		name, tail string
		success    bool
	}{
		{"normal", "data: [DONE]\n\ndata: broken\n", true},
		{"finish", "data: {\"choices\":[{\"finish_reason\":\"stop\"}]}\n", true},
		{"truncated", "", false},
		{"corrupt", "data: {\ndata: [DONE]\n", false},
		{"length", "data: {\"choices\":[{\"finish_reason\":\"length\"}]}\ndata: [DONE]\n", false},
		{"service_error", "data: {\"error\":{\"message\":\"failed\"}}\ndata: [DONE]\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readChatStream(strings.NewReader(draft+tc.tail), func(string) {})
			if tc.success && (got != "draft" || err != nil) || !tc.success && (got != "" || err == nil) {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
	result, err := readChatStream(io.MultiReader(strings.NewReader(draft), brokenResponse{}), func(string) {})
	if result != "" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("unexpected stream error: %q %v", result, err)
	}
}
