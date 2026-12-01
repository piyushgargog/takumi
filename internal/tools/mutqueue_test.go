package tools

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestMutQueueSerializes(t *testing.T) {
	q := NewMutationQueue()
	ctx := context.Background()
	var mu sync.Mutex
	var order []int

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := q.Do(ctx, "/same/path", func() (string, error) {
				mu.Lock()
				order = append(order, n)
				mu.Unlock()
				time.Sleep(10 * time.Millisecond)
				return "", nil
			})
			if err != nil {
				t.Errorf("Do: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if len(order) != 5 {
		t.Errorf("order len = %d", len(order))
	}
	// Different paths run in parallel — just verify no deadlock/error.
	_, err := q.Do(ctx, "/other/path", func() (string, error) { return "ok", nil })
	if err != nil {
		t.Errorf("Do other path: %v", err)
	}
}

func TestMutQueueCtxCancel(t *testing.T) {
	q := NewMutationQueue()
	ctx := context.Background()
	// Occupy the path with a slow op.
	slowDone := make(chan struct{})
	go func() {
		q.Do(ctx, "/p", func() (string, error) {
			time.Sleep(200 * time.Millisecond)
			close(slowDone)
			return "", nil
		})
	}()
	time.Sleep(20 * time.Millisecond)
	cctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, err := q.Do(cctx, "/p", func() (string, error) { return "", nil })
	if err == nil {
		t.Error("expected ctx error while waiting")
	}
	<-slowDone
}
