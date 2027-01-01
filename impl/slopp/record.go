package slopp

import "sort"

// VRecord is an immutable record: a persistent binary tree keyed by a
// hash of the key (expected O(log n) per get/set/without), with an
// insertion sequence number per key for ordered iteration.
type VRecord struct {
	root    *rnode
	small   []rentry // non-nil for small records, in insertion order
	size    int
	nextSeq int
}

type rentry struct {
	k   string
	v   Value
	seq int
}

type rnode struct {
	h    uint64
	es   []rentry // keys sharing this hash
	l, r *rnode
}

func keyHash(k string) uint64 {
	x := uint64(14695981039346656037) // FNV-1a, inline: no hasher or []byte allocation
	for i := 0; i < len(k); i++ {
		x ^= uint64(k[i])
		x *= 1099511628211
	}
	// splitmix finalizer: spread bits so the tree stays balanced.
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// NewRecord builds a record from parallel key/value slices (later keys win,
// keeping the first position).
func NewRecord(keys []string, vals []Value) *VRecord {
	b := newRecordBuilder(len(keys))
	for i, k := range keys {
		b.set(k, vals[i])
	}
	return b.record()
}

// recordBuilder collects fields and builds the record's tree once, instead
// of one persistent Set per field. Same rules as Set: a later value for a
// key replaces the earlier one, which keeps its place.
type recordBuilder struct {
	es  []rentry
	hs  []uint64
	idx map[string]int // only for larger records; small ones scan
}

func newRecordBuilder(n int) *recordBuilder {
	return &recordBuilder{es: make([]rentry, 0, n), hs: make([]uint64, 0, n)}
}

const builderScanMax = 16
const recordSmallMax = 8

func (b *recordBuilder) has(k string) bool {
	if b.idx != nil {
		_, ok := b.idx[k]
		return ok
	}
	for i := range b.es {
		if b.es[i].k == k {
			return true
		}
	}
	return false
}

func (b *recordBuilder) set(k string, v Value) {
	if b.idx != nil {
		if i, ok := b.idx[k]; ok {
			b.es[i].v = v
			return
		}
		b.idx[k] = len(b.es)
	} else {
		for i := range b.es {
			if b.es[i].k == k {
				b.es[i].v = v
				return
			}
		}
		if len(b.es) == builderScanMax {
			b.idx = make(map[string]int, 2*builderScanMax)
			for i, e := range b.es {
				b.idx[e.k] = i
			}
			b.idx[k] = len(b.es)
		}
	}
	b.es = append(b.es, rentry{k, v, len(b.es)})
	b.hs = append(b.hs, keyHash(k))
}

// record builds a balanced tree: entries sorted by hash, the middle one at
// the root, all nodes in one allocation.
func (b *recordBuilder) record() *VRecord {
	n := len(b.es)
	if n == 0 {
		return &VRecord{}
	}
	if n <= recordSmallMax {
		return &VRecord{small: b.es, size: n, nextSeq: n}
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return b.hs[order[i]] < b.hs[order[j]] })
	es := make([]rentry, n)
	// groups of equal hashes become one node each
	type group struct {
		h          uint64
		start, end int
	}
	groups := make([]group, 0, n)
	for i, o := range order {
		es[i] = b.es[o]
		if len(groups) > 0 && groups[len(groups)-1].h == b.hs[o] {
			groups[len(groups)-1].end = i + 1
		} else {
			groups = append(groups, group{b.hs[o], i, i + 1})
		}
	}
	nodes := make([]rnode, len(groups))
	var build func(lo, hi int) *rnode
	build = func(lo, hi int) *rnode {
		if lo >= hi {
			return nil
		}
		mid := (lo + hi) / 2
		g := groups[mid]
		nd := &nodes[mid]
		nd.h = g.h
		nd.es = es[g.start:g.end:g.end] // full slice: rset copies before appending
		nd.l = build(lo, mid)
		nd.r = build(mid+1, hi)
		return nd
	}
	return &VRecord{root: build(0, len(groups)), size: n, nextSeq: n}
}

// Len is the number of keys.
func (r *VRecord) Len() int { return r.size }

// Get looks up a key.
func (r *VRecord) Get(k string) (Value, bool) {
	if r.small != nil {
		for i := range r.small {
			if r.small[i].k == k {
				return r.small[i].v, true
			}
		}
		return nil, false
	}
	h := keyHash(k)
	n := r.root
	for n != nil {
		switch {
		case h < n.h:
			n = n.l
		case h > n.h:
			n = n.r
		default:
			for _, e := range n.es {
				if e.k == k {
					return e.v, true
				}
			}
			return nil, false
		}
	}
	return nil, false
}

// Set returns a record with k bound to v (an existing key keeps its place).
func (r *VRecord) Set(k string, v Value) *VRecord {
	if r.small != nil || (r.root == nil && r.size == 0) {
		cur := r.small
		for i := range cur {
			if cur[i].k == k {
				es := append([]rentry(nil), cur...)
				es[i].v = v
				return &VRecord{small: es, size: r.size, nextSeq: r.nextSeq}
			}
		}
		if r.size < recordSmallMax {
			es := make([]rentry, len(cur), len(cur)+1)
			copy(es, cur)
			es = append(es, rentry{k, v, r.nextSeq})
			return &VRecord{small: es, size: r.size + 1, nextSeq: r.nextSeq + 1}
		}
		// Growing past the small representation: build a tree once.
		b := newRecordBuilder(r.size + 1)
		for _, e := range cur {
			b.set(e.k, e.v)
		}
		b.set(k, v)
		return b.record()
	}
	added := false
	root := rset(r.root, keyHash(k), k, v, r.nextSeq, &added)
	out := &VRecord{root: root, size: r.size, nextSeq: r.nextSeq}
	if added {
		out.size++
		out.nextSeq++
	}
	return out
}

func rset(n *rnode, h uint64, k string, v Value, seq int, added *bool) *rnode {
	if n == nil {
		*added = true
		return &rnode{h: h, es: []rentry{{k, v, seq}}}
	}
	c := *n
	switch {
	case h < n.h:
		c.l = rset(n.l, h, k, v, seq, added)
	case h > n.h:
		c.r = rset(n.r, h, k, v, seq, added)
	default:
		c.es = make([]rentry, len(n.es), len(n.es)+1)
		copy(c.es, n.es)
		for i := range c.es {
			if c.es[i].k == k {
				c.es[i].v = v
				return &c
			}
		}
		*added = true
		c.es = append(c.es, rentry{k, v, seq})
	}
	return &c
}

// Without returns a record without k.
func (r *VRecord) Without(k string) *VRecord {
	if r.small != nil {
		for i := range r.small {
			if r.small[i].k == k {
				if r.size == 1 {
					return &VRecord{}
				}
				es := make([]rentry, 0, r.size-1)
				es = append(es, r.small[:i]...)
				es = append(es, r.small[i+1:]...)
				return &VRecord{small: es, size: r.size - 1, nextSeq: r.nextSeq}
			}
		}
		return r
	}
	if _, ok := r.Get(k); !ok {
		return r
	}
	return &VRecord{root: rdel(r.root, keyHash(k), k), size: r.size - 1, nextSeq: r.nextSeq}
}

func rdel(n *rnode, h uint64, k string) *rnode {
	c := *n
	switch {
	case h < n.h:
		c.l = rdel(n.l, h, k)
		return &c
	case h > n.h:
		c.r = rdel(n.r, h, k)
		return &c
	}
	if len(n.es) > 1 {
		c.es = nil
		for _, e := range n.es {
			if e.k != k {
				c.es = append(c.es, e)
			}
		}
		return &c
	}
	if n.l == nil {
		return n.r
	}
	if n.r == nil {
		return n.l
	}
	min := n.r
	for min.l != nil {
		min = min.l
	}
	return &rnode{h: min.h, es: min.es, l: n.l, r: rdelMin(n.r)}
}

func rdelMin(n *rnode) *rnode {
	if n.l == nil {
		return n.r
	}
	c := *n
	c.l = rdelMin(n.l)
	return &c
}

func (r *VRecord) entries() []rentry {
	if r.small != nil {
		return r.small
	}
	var out []rentry
	var walk func(*rnode)
	walk = func(n *rnode) {
		if n == nil {
			return
		}
		walk(n.l)
		out = append(out, n.es...)
		walk(n.r)
	}
	walk(r.root)
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out
}

// Keys returns the keys in insertion order.
func (r *VRecord) Keys() []string {
	es := r.entries()
	ks := make([]string, len(es))
	for i, e := range es {
		ks[i] = e.k
	}
	return ks
}

func (r *VRecord) each(f func(k string, v Value)) {
	for _, e := range r.entries() {
		f(e.k, e.v)
	}
}
