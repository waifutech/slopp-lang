package slopp

import (
	"hash/fnv"
	"math"
)

// randSeq is a counter-based generator: number i of a sequence is a pure
// function of (seed, i), so `start` skips ahead in O(1).
type randSeq struct {
	seed uint64
	n    uint64
}

func splitmix(x uint64) uint64 {
	x += 0x9E3779B97F4A7C15
	x = (x ^ (x >> 30)) * 0xBF58476D1CE4E5B9
	x = (x ^ (x >> 27)) * 0x94D049BB133111EB
	return x ^ (x >> 31)
}

func (s *randSeq) next() float64 {
	x := splitmix(s.seed ^ splitmix(s.n))
	s.n++
	return float64(x>>11) / (1 << 53)
}

func seedOf(v Value) (uint64, *VFailure) {
	switch x := v.(type) {
	case VNumber:
		return splitmix(math.Float64bits(float64(x))), nil
	case VInt:
		f, _ := x.float64()
		return splitmix(math.Float64bits(f)), nil
	case VString:
		h := fnv.New64a()
		h.Write([]byte(x))
		return h.Sum64(), nil
	}
	return 0, NewFailure("random.seeded needs a number or a string as the seed, got %s", article(v))
}

func (it *Interp) randomSeeded(a []Value) Value {
	seed, fl := seedOf(a[0])
	if fl != nil {
		return fl
	}
	start := 0
	if len(a) == 2 {
		if start, fl = wantInt("@random.seeded", a[1]); fl != nil {
			return fl
		}
		if start < 0 {
			return NewFailure("random.seeded needs a start of 0 or more, got %d", start)
		}
	}
	return it.newHandle("random", &randSeq{seed: seed, n: uint64(start)})
}

// randomNext is @random.next(s): the next number of a seeded sequence.
func randomNext(v Value) Value {
	h, fl := wantHandle("random.next", "random", "@random.seeded", v)
	if fl != nil {
		return fl
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	return VNumber(h.State.(*randSeq).next())
}
