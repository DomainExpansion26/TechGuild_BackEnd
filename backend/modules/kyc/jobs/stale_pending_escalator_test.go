package jobs

import (
	"context"
	"testing"
)

func TestRunStalePendingEscalator_StopsWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// A nil service proves the tick returns before touching the service once
	// the context is cancelled.
	runStalePendingEscalator(ctx, nil)
}
