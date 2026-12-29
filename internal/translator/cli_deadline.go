package translator

import (
	"context"
	"errors"
	"time"
)

// A batch may take several minutes even while the CLI is returning text.
// Ignore stderr, protocol chatter and empty deltas. Always bound the lifetime
// of the process tree even if a tool produces output indefinitely.
const (
	cliIdleLimit = 4 * time.Minute
	cliRunLimit  = 15 * time.Minute
)

type cliTimeout string

func (e cliTimeout) Error() string { return string(e) }
func (e cliTimeout) Unwrap() error { return context.DeadlineExceeded }

const (
	cliIdleTimeout  cliTimeout = "本机 CLI 已连续 4 分钟没有输出正文，请检查连接或减小单批字数"
	cliTotalTimeout cliTimeout = "本机 CLI 单次运行已达 15 分钟，请减小单批字数后重试"
)

func cliRunContext(parent context.Context) (context.Context, func(), func()) {
	bounded, stop := context.WithTimeoutCause(parent, cliRunLimit, cliTotalTimeout)
	ctx, cancel := context.WithCancelCause(bounded)
	timer := time.AfterFunc(cliIdleLimit, func() { cancel(cliIdleTimeout) })
	progress := func() { timer.Reset(cliIdleLimit) }
	return ctx, progress, func() {
		timer.Stop()
		cancel(nil)
		stop()
	}
}

func cliContextError(ctx context.Context) error {
	err := context.Cause(ctx)
	var limit cliTimeout
	if errors.As(err, &limit) {
		return limit
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return cliTimeout("等待本机 CLI 回复超时，请检查连接或减小请求内容")
	}
	// Never propagate cancellation reasons from another worker to a block.
	return ctx.Err()
}
