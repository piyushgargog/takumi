package tools

import (
	"context"
	"encoding/json"
	"sync"
)

// MutationQueue serializes file mutations (ported from Pi's
// core/tools/file-mutation-queue.ts). Parallel tool calls can otherwise
// race: two edits to the same file interleaving reads and writes loses
// one of them. Mutations to the SAME path run in order; different paths
// stay parallel.
type MutationQueue struct {
	mu     sync.Mutex
	queues map[string]chan struct{}
}

func NewMutationQueue() *MutationQueue {
	return &MutationQueue{queues: map[string]chan struct{}{}}
}

// Do runs fn serialized per path. ctx cancellation is respected while waiting.
func (q *MutationQueue) Do(ctx context.Context, path string, fn func() (string, error)) (string, error) {
	q.mu.Lock()
	prev, ok := q.queues[path]
	mine := make(chan struct{})
	q.queues[path] = mine
	q.mu.Unlock()

	// Wait for the previous mutation on this path.
	if ok {
		select {
		case <-prev:
		case <-ctx.Done():
			q.mu.Lock()
			if q.queues[path] == mine {
				delete(q.queues, path)
			}
			close(mine)
			q.mu.Unlock()
			return "", ctx.Err()
		}
	}
	defer func() {
		q.mu.Lock()
		if q.queues[path] == mine {
			delete(q.queues, path)
		}
		close(mine)
		q.mu.Unlock()
	}()
	return fn()
}

// pathOf extracts the "path" arg for queue keying; empty if absent.
func pathOf(args json.RawMessage) string {
	var a struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return ""
	}
	return a.Path
}
