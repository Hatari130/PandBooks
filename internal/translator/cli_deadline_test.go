package translator

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestCLIProgressExtendsIdleDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, progress, cleanup := cliRunContext(t.Context())
		defer cleanup()
		events := claudeEvents{onDelta: func(string) { progress() }}
		time.Sleep(3 * time.Minute)
		events.Write([]byte("{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"正文\"}}}\n"))
		time.Sleep(3 * time.Minute)
		if ctx.Err() != nil {
			t.Fatal("killed a CLI while it was still making progress")
		}
		events.Write([]byte("{\"type\":\"ping\"}\n"))
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()
		if err := cliContextError(ctx); err != cliIdleTimeout || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}

func TestCLITotalLimitAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, progress, cleanup := cliRunContext(t.Context())
		defer cleanup()
		for range 14 {
			time.Sleep(time.Minute)
			progress()
		}
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()
		if err := cliContextError(ctx); err != cliTotalTimeout {
			t.Fatal(err)
		}
	})
	parent, stop := context.WithCancel(context.Background())
	ctx, _, cleanup := cliRunContext(parent)
	defer cleanup()
	stop()
	if !errors.Is(cliContextError(ctx), context.Canceled) {
		t.Fatal("pause must not become a timeout")
	}
}
