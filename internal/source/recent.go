package source

import (
	"container/list"
	"encoding/json"
	"os"
	"sync"
	"time"

	"opencode-dashboard/internal/stats"
)

// Recent holds immutable, normalized results. Callers pin pricing and the
// generation before reading and recheck the generation before publication.
// A bounded snapshot still expires as usual. Only matching inputs survive.
type Recent[T any] struct {
	mu    sync.Mutex
	items map[string]*list.Element
	order list.List
	bytes int64
}

type recentEntry[T any] struct {
	key, pricing string
	generation   uint64
	value        T
	size         int64
}

const recentBudget = 64 << 20
const maxRecentGroups = 256

func (r *Recent[T]) Get(key, pricing string, generation uint64) (T, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.items[key]; e != nil {
		item := e.Value.(recentEntry[T])
		if item.pricing == pricing && item.generation == generation {
			r.order.MoveToFront(e)
			return item.value, true
		}
	}
	var zero T
	return zero, false
}

func (r *Recent[T]) Put(key, pricing string, generation uint64, value T, size int64) {
	if key == "" || size > recentBudget {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items == nil {
		r.items = make(map[string]*list.Element)
	}
	if e := r.items[key]; e != nil {
		r.remove(e)
	}
	for r.bytes+size > recentBudget || r.order.Len() >= maxRecentGroups {
		r.remove(r.order.Back())
	}
	r.items[key] = r.order.PushFront(recentEntry[T]{key, pricing, generation, value, size})
	r.bytes += size
}

func (r *Recent[T]) remove(e *list.Element) {
	item := r.order.Remove(e).(recentEntry[T])
	r.bytes -= item.size
	delete(r.items, item.key)
}

func (r *Recent[T]) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items = nil
	r.order.Init()
	r.bytes = 0
}

// PathUnit includes absent optional sidecars so their appearance invalidates
// the unit. Permission or I/O failures must never count as an unchanged file.
func PathUnit(paths []string) (BatchUnit, error) {
	var failure error
	unit := FileUnit(paths, func(path string) (string, int64, time.Time) {
		st, err := os.Stat(path)
		if err != nil {
			if !os.IsNotExist(err) {
				failure = err
			}
			return path, -1, time.Time{}
		}
		return path, st.Size(), st.ModTime()
	})
	if unit.Bytes < 0 {
		unit.Bytes = 0
	}
	return unit, failure
}

// MessageWeight estimates the retained bytes of normalized detail, allowing
// for the fixed record, maps and nested structs in addition to display text.
func MessageWeight(text, reasoning []stats.MessagePart, tools []stats.ToolPart) int64 {
	size := int64(1024 + 128*(len(text)+len(reasoning)) + 512*len(tools))
	for _, part := range text {
		size += int64(len(part.Text))
	}
	for _, part := range reasoning {
		size += int64(len(part.Text))
	}
	for _, part := range tools {
		size += int64(len(part.State.Output))
		if part.State.Input != nil {
			raw, _ := json.Marshal(part.State.Input)
			size += int64(len(raw))
		}
	}
	return size
}
