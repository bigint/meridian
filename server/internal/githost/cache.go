package githost

import (
	"container/list"
	"sync"
)

// The caches' limits, in bytes. Variables so the tests can lower them.
var (
	etagCacheLimit = 16 << 20 // ETag answers in all
	etagEntryLimit = 1 << 20  // one ETag answer
	blobCacheLimit = 32 << 20 // blobs by SHA
)

// lru is an in-memory cache bounded by the bytes its values hold, least
// recently used out first. It is safe for concurrent use.
type lru[V any] struct {
	limit, entryLimit int // entryLimit 0: limit
	sizeOf            func(V) int

	mu    sync.Mutex
	size  int
	order *list.List // of *lruItem[V], most recently used first
	items map[string]*list.Element
}

type lruItem[V any] struct {
	key   string
	value V
	size  int
}

func newLRU[V any](limit, entryLimit int, sizeOf func(V) int) *lru[V] {
	if entryLimit <= 0 || entryLimit > limit {
		entryLimit = limit
	}
	return &lru[V]{limit: limit, entryLimit: entryLimit, sizeOf: sizeOf, order: list.New(), items: map[string]*list.Element{}}
}

func (c *lru[V]) get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		var zero V
		return zero, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*lruItem[V]).value, true
}

// add keeps value under key, dropping the least recently used values until
// it fits. A value over the entry limit is not kept, and replaces nothing.
func (c *lru[V]) add(key string, value V) {
	size := len(key) + c.sizeOf(value)
	if size > c.entryLimit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.remove(el)
	}
	for c.size+size > c.limit {
		c.remove(c.order.Back())
	}
	c.items[key] = c.order.PushFront(&lruItem[V]{key: key, value: value, size: size})
	c.size += size
}

// remove drops one element. Callers hold the lock.
func (c *lru[V]) remove(el *list.Element) {
	item := c.order.Remove(el).(*lruItem[V])
	delete(c.items, item.key)
	c.size -= item.size
}
