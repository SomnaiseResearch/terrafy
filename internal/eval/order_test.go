package eval

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInOrderStartsRunsInIndexOrder(t *testing.T) {
	// One slot: the calls must run strictly in index order. Goroutines that
	// compete for the slot would start in any order.
	var mu sync.Mutex
	var got []int
	inOrder(context.Background(), 200, 1, func(i int) {
		mu.Lock()
		got = append(got, i)
		mu.Unlock()
	})
	if len(got) != 200 {
		t.Fatalf("%d calls, want 200", len(got))
	}
	for i, v := range got {
		if v != i {
			t.Fatalf("call %d was job %d: runs must start in order", i, v)
		}
	}
}

func TestInOrderLimitsParallelRuns(t *testing.T) {
	var running, most, calls atomic.Int32
	inOrder(context.Background(), 30, 3, func(int) {
		n := running.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		running.Add(-1)
		calls.Add(1)
	})
	if calls.Load() != 30 || most.Load() > 3 {
		t.Errorf("calls %d, at most %d at once; want 30 and at most 3", calls.Load(), most.Load())
	}
}

func TestInOrderStopsStartingWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	inOrder(ctx, 50, 1, func(i int) {
		calls.Add(1)
		if i == 4 {
			cancel()
		}
	})
	if calls.Load() != 5 {
		t.Errorf("%d calls, want 5: no call may start after the cancellation", calls.Load())
	}
}
