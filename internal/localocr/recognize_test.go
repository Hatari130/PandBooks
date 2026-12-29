package localocr

import (
	"context"
	"errors"
	"testing"
)

func TestPageConstraints(t *testing.T) {
	for _, n := range []int{-1, 0, 5, 4010, 5000} {
		if _, err := Recognize(t.Context(), []byte{1}, n, n, ""); err == nil {
			t.Fatalf("bad dimensions accepted: %d", n)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := Recognize(ctx, []byte{1}, 1, 1, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
}

func TestQueuedPageCanBeCancelled(t *testing.T) {
	slot <- struct{}{}
	defer func() { <-slot }()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := Recognize(ctx, make([]byte, 32*32), 32, 32, ""); done <- err }()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked scan ignored cancellation: %v", err)
	}
}
