package breaker

import (
	"context"
	"time"
)

// Probe checks a dependency every interval and reports the result to the
// breaker, so the breaker can open before a user's request fails, and
// close again once the dependency answers (ADR-0004). While the breaker is
// open the probe waits; once the cool-down has passed, the probe's next
// check is the half-open trial. Probe returns when ctx is done.
func Probe(ctx context.Context, b *Breaker, interval, timeout time.Duration, check func(context.Context) error) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if b.State() != Open {
			cctx, cancel := context.WithTimeout(ctx, timeout)
			err := check(cctx)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				b.Failure("probe: " + err.Error())
			} else {
				b.Success("probe ok")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
