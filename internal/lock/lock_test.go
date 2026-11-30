package lock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAcquireWaitsForHolder(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	first, err := Acquire(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	busy := false
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, func() { busy = true }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second Acquire while held: %v", err)
	}
	if !busy {
		t.Fatal("onBusy not called")
	}
	first.Release()
	second, err := Acquire(context.Background(), nil)
	if err != nil {
		t.Fatalf("Acquire after release: %v", err)
	}
	second.Release()
}
