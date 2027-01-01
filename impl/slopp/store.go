package slopp

import (
	"container/list"
	"math"
	"sort"
	"time"
)

// A store is an in-memory key-value table behind a handle (<store n>).
// Entries are immutable: a write replaces the entry, so update can check
// "unchanged since f read it" by pointer. The handle's mutex guards the
// table; f (update, cached) always runs without it.

const (
	defaultStoreMax    = 10_000
	storeUpdateTries   = 100
	storeSweepPerSet   = 8
	storeEntryOverhead = 8
)

type storeEntry struct {
	key     string
	v       Value
	expires time.Time // zero: never
	size    int
	el      *list.Element // in lru; front = most recent
}

type storeData struct {
	m        map[string]*storeEntry
	lru      *list.List
	max      int // 0: no limit
	maxBytes int // 0: no limit
	bytes    int
	ttl      time.Duration // 0: none
	loading  map[string]*storeLoad
	now      func() time.Time
}

// storeLoad is a cached() computation in progress.
type storeLoad struct {
	done chan struct{}
	v    Value
	err  error
}

func newStoreData() *storeData {
	return &storeData{m: map[string]*storeEntry{}, lru: list.New(), max: defaultStoreMax,
		loading: map[string]*storeLoad{}, now: time.Now}
}

func (it *Interp) newStore(a []Value) Value {
	d := newStoreData()
	if len(a) == 1 {
		opts, fl := wantRec("@store", a[0])
		if fl != nil {
			return fl
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "max", "max_bytes":
				n, fl := optWhole(k, v)
				if fl != nil {
					bad = fl
				} else if k == "max" {
					d.max = n
				} else {
					d.maxBytes = n
				}
			case "ttl":
				ttl, fl := optSeconds("store", k, v)
				if fl != nil {
					bad = fl
				}
				d.ttl = ttl
			default:
				bad = NewFailure("store: unknown option %s (use max, ttl, max_bytes)", k)
			}
		})
		if bad != nil {
			return bad
		}
	}
	return it.newHandle("store", d)
}

// defaultStore is the interpreter's one shared store.
func (it *Interp) defaultStore(a []Value) Value {
	if len(a) > 0 {
		return NewFailure("the default store can't be configured; make your own with @store({...})")
	}
	sh := it.shared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.defaultStore == nil {
		sh.handleSeq["store"]++
		sh.defaultStore = &VHandle{Kind: "store", N: sh.handleSeq["store"], State: newStoreData()}
	}
	return sh.defaultStore
}

func optWhole(k string, v Value) (int, *VFailure) {
	if _, ok := v.(VNil); ok {
		return 0, nil
	}
	n, ok := asFloat(v)
	if !ok || float64(n) != math.Trunc(float64(n)) || n < 1 || n > 1e15 {
		return 0, NewFailure("store needs %s as a positive whole number or nil", k)
	}
	return int(n), nil
}

func optSeconds(what, k string, v Value) (time.Duration, *VFailure) {
	if _, ok := v.(VNil); ok {
		return 0, nil
	}
	n, ok := asFloat(v)
	if !ok || !(n > 0) || math.IsInf(float64(n), 0) {
		return 0, NewFailure("%s needs %s as a positive number of seconds or nil", what, k)
	}
	return time.Duration(float64(n) * float64(time.Second)), nil
}

// storeArgs checks the store handle and the key.
func storeArgs(op string, a []Value) (*VHandle, *storeData, string, *VFailure) {
	h, fl := wantHandle(op, "store", "@store()", a[0])
	if fl != nil {
		return nil, nil, "", fl
	}
	if len(a) < 2 {
		return h, h.State.(*storeData), "", nil
	}
	k, ok := a[1].(VString)
	if !ok {
		return nil, nil, "", NewFailure("store keys are text, got %s", article(a[1]))
	}
	return h, h.State.(*storeData), string(k), nil
}

// live returns the entry for k if present and not expired (locked).
func (d *storeData) live(k string) *storeEntry {
	e := d.m[k]
	if e == nil {
		return nil
	}
	if !e.expires.IsZero() && !d.now().Before(e.expires) {
		d.remove(e)
		return nil
	}
	return e
}

func (d *storeData) remove(e *storeEntry) {
	d.lru.Remove(e.el)
	delete(d.m, e.key)
	d.bytes -= e.size
}

// put stores v under k (locked); v is already checked and compacted.
func (d *storeData) put(k string, v Value, ttl time.Duration, size int) *storeEntry {
	if old := d.m[k]; old != nil {
		d.remove(old)
	}
	e := &storeEntry{key: k, v: v, size: size}
	if ttl == 0 {
		ttl = d.ttl
	}
	if ttl > 0 {
		e.expires = d.now().Add(ttl)
	}
	e.el = d.lru.PushFront(e)
	d.m[k] = e
	d.bytes += size
	d.sweep()
	for d.max > 0 && len(d.m) > d.max {
		d.remove(d.lru.Back().Value.(*storeEntry))
	}
	for d.maxBytes > 0 && d.bytes > d.maxBytes && d.lru.Len() > 1 {
		d.remove(d.lru.Back().Value.(*storeEntry))
	}
	return e
}

// sweep removes a few expired entries, oldest-used first.
func (d *storeData) sweep() {
	now := d.now()
	el := d.lru.Back()
	for i := 0; i < storeSweepPerSet && el != nil; i++ {
		prev := el.Prev()
		e := el.Value.(*storeEntry)
		if !e.expires.IsZero() && !now.Before(e.expires) {
			d.remove(e)
		}
		el = prev
	}
}

// storable checks and compacts a value for storing; size is its estimate.
func storable(d *storeData, v Value) (Value, int, *VFailure) {
	c, size, ok := compact(v)
	if !ok {
		return nil, 0, NewFailure("a store can't hold functions")
	}
	size += storeEntryOverhead
	if d.maxBytes > 0 && size > d.maxBytes {
		return nil, 0, NewFailure("value too big for this store (%d bytes, limit %d)", size-storeEntryOverhead, d.maxBytes)
	}
	return c, size, nil
}

// compact copies lists into fresh backing arrays (a slice of a big list
// would otherwise keep all of it alive), estimates the size, and reports
// false when a function is inside.
func compact(v Value) (Value, int, bool) {
	switch x := v.(type) {
	case VString:
		return x, len(x), true
	case *VFunc:
		return nil, 0, false
	case *VList:
		out := make([]Value, x.Len())
		size := 0
		for i, e := range x.Elems() {
			c, n, ok := compact(e)
			if !ok {
				return nil, 0, false
			}
			out[i], size = c, size+n+8
		}
		return NewList(out), size, true
	case *VRecord:
		keys := x.Keys()
		vals := make([]Value, len(keys))
		size := 0
		for i, k := range keys {
			e, _ := x.Get(k)
			c, n, ok := compact(e)
			if !ok {
				return nil, 0, false
			}
			vals[i], size = c, size+len(k)+n+8
		}
		return NewRecord(keys, vals), size, true
	}
	return v, 8, true
}

var storeOps = map[string]handleOpDef{
	"store.get": {2, 3, pureFn(func(_ *Ctx, a []Value) Value {
		h, d, k, fl := storeArgs("store.get", a)
		if fl != nil {
			return fl
		}
		h.Mu.Lock()
		defer h.Mu.Unlock()
		if e := d.live(k); e != nil {
			d.lru.MoveToFront(e.el)
			return e.v
		}
		if len(a) == 3 {
			return a[2]
		}
		return VNil{}
	})},
	"store.set": {3, 4, pureFn(func(_ *Ctx, a []Value) Value {
		h, d, k, fl := storeArgs("store.set", a)
		if fl != nil {
			return fl
		}
		var ttl time.Duration
		if len(a) == 4 {
			opts, fl := wantRec("@store.set", a[3])
			if fl != nil {
				return fl
			}
			var bad *VFailure
			opts.each(func(ok string, ov Value) {
				if bad != nil {
					return
				}
				if ok != "ttl" {
					bad = NewFailure("store.set: unknown option %s (use ttl)", ok)
					return
				}
				ttl, bad = optSeconds("store.set", "ttl", ov)
			})
			if bad != nil {
				return bad
			}
		}
		v, size, fl := storable(d, a[2])
		if fl != nil {
			return fl
		}
		h.Mu.Lock()
		defer h.Mu.Unlock()
		d.put(k, v, ttl, size)
		return v
	})},
	"store.delete": {2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		h, d, k, fl := storeArgs("store.delete", a)
		if fl != nil {
			return fl
		}
		h.Mu.Lock()
		defer h.Mu.Unlock()
		if e := d.m[k]; e != nil {
			d.remove(e)
		}
		return VNil{}
	})},
	"store.clear": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		h, d, _, fl := storeArgs("store.clear", a)
		if fl != nil {
			return fl
		}
		h.Mu.Lock()
		defer h.Mu.Unlock()
		d.m, d.bytes = map[string]*storeEntry{}, 0
		d.lru.Init()
		return VNil{}
	})},
	"store.keys": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		h, d, _, fl := storeArgs("store.keys", a)
		if fl != nil {
			return fl
		}
		h.Mu.Lock()
		defer h.Mu.Unlock()
		var keys []string
		for k := range d.m {
			if d.live(k) != nil {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		out := make([]Value, len(keys))
		for i, k := range keys {
			out[i] = VString(k)
		}
		return NewList(out)
	})},
	"store.update": {4, 4, func(c *Ctx, a []Value) (Value, error) {
		h, d, k, fl := storeArgs("store.update", a)
		if fl != nil {
			return fl, nil
		}
		f, fl := wantFunc("@store.update", a[2])
		if fl != nil {
			return fl, nil
		}
		for try := 0; try < storeUpdateTries; try++ {
			h.Mu.Lock()
			seen := d.live(k)
			cur := a[3]
			if seen != nil {
				cur = seen.v
			}
			h.Mu.Unlock()
			nv, err := c.Call(f, cur)
			if err != nil {
				return nil, err
			}
			if _, failed := nv.(*VFailure); failed {
				return nv, nil
			}
			v, size, fl := storable(d, nv)
			if fl != nil {
				return fl, nil
			}
			h.Mu.Lock()
			if d.live(k) == seen {
				d.put(k, v, 0, size)
				h.Mu.Unlock()
				return v, nil
			}
			h.Mu.Unlock()
		}
		return NewFailure("update on key %s gave up after %d tries", k, storeUpdateTries), nil
	}},
	"store.cached": {4, 4, func(c *Ctx, a []Value) (Value, error) {
		h, d, k, fl := storeArgs("store.cached", a)
		if fl != nil {
			return fl, nil
		}
		ttl, fl := optSeconds("store.cached", "ttl", a[2])
		if fl != nil {
			return fl, nil
		}
		f, fl := wantFunc("@store.cached", a[3])
		if fl != nil {
			return fl, nil
		}
		h.Mu.Lock()
		if e := d.live(k); e != nil {
			d.lru.MoveToFront(e.el)
			h.Mu.Unlock()
			return e.v, nil
		}
		if ld, ok := d.loading[k]; ok {
			h.Mu.Unlock()
			select {
			case <-ld.done:
				return ld.v, ld.err
			case <-c.It.taskCtx().Done():
				return nil, &cancelError{}
			}
		}
		ld := &storeLoad{done: make(chan struct{})}
		d.loading[k] = ld
		h.Mu.Unlock()

		ld.v, ld.err = c.Call(f)
		h.Mu.Lock()
		delete(d.loading, k)
		if ld.err == nil {
			if _, failed := ld.v.(*VFailure); !failed {
				v, size, sfl := storable(d, ld.v)
				if sfl != nil {
					ld.v = sfl
				} else {
					if ttl == 0 {
						ttl = -1 // nil ttl: never expires, even with a store ttl
					}
					e := d.put(k, v, max(ttl, 0), size)
					if ttl < 0 {
						e.expires = time.Time{}
					}
					ld.v = v
				}
			}
		}
		h.Mu.Unlock()
		close(ld.done)
		return ld.v, ld.err
	}},
}
