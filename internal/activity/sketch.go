package activity

import (
	"hash/fnv"
	"math"
	"math/bits"
	"slices"
)

const (
	// exactLimit is how many distinct wallets a sketch holds exactly before it turns into registers.
	exactLimit   = 256
	registerBits = 11
	registers    = 1 << registerBits
)

// Sketch counts distinct wallets. Up to exactLimit it is the exact set of their hashes; past that it is
// a HyperLogLog, whose estimate has a standard error of about 2.3%. Either form merges with the other,
// so a wallet active in many buckets counts once over any range.
type Sketch struct {
	exact map[uint64]struct{}
	regs  []uint8
}

// Address is a 20-byte account address. The zero value stands for a contract creation.
type Address [20]byte

// hashAddress spreads an address over 64 bits. FNV alone leaves the high bits of similar inputs
// correlated, which a HyperLogLog reads directly, hence the finalizer.
func hashAddress(a Address) uint64 {
	f := fnv.New64a()
	_, _ = f.Write(a[:])
	x := f.Sum64()
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// Add counts a wallet.
func (s *Sketch) Add(a Address) { s.addHash(hashAddress(a)) }

func (s *Sketch) addHash(x uint64) {
	if s.regs != nil {
		i := x >> (64 - registerBits)
		s.regs[i] = max(s.regs[i], uint8(bits.LeadingZeros64(x<<registerBits|1<<(registerBits-1))+1))
		return
	}
	if s.exact == nil {
		s.exact = map[uint64]struct{}{}
	}
	s.exact[x] = struct{}{}
	if len(s.exact) > exactLimit {
		s.spread()
	}
}

func (s *Sketch) spread() {
	hashes := s.exact
	s.exact, s.regs = nil, make([]uint8, registers)
	for x := range hashes {
		s.addHash(x)
	}
}

// Merge adds every wallet of o.
func (s *Sketch) Merge(o Sketch) {
	if o.regs != nil && s.regs == nil {
		s.spread()
	}
	for x := range o.exact {
		s.addHash(x)
	}
	for i, r := range o.regs {
		s.regs[i] = max(s.regs[i], r)
	}
}

// Count is the number of distinct wallets: exact up to exactLimit, an estimate above it.
func (s *Sketch) Count() uint64 {
	if s.regs == nil {
		return uint64(len(s.exact))
	}
	sum, empty := 0.0, 0
	for _, r := range s.regs {
		sum += math.Ldexp(1, -int(r))
		if r == 0 {
			empty++
		}
	}
	const m = float64(registers)
	estimate := 0.7213 / (1 + 1.079/m) * m * m / sum
	if estimate <= 2.5*m && empty > 0 {
		estimate = m * math.Log(m/float64(empty))
	}
	return uint64(math.Round(estimate))
}

func (s *Sketch) hashes() []uint64 {
	out := make([]uint64, 0, len(s.exact))
	for x := range s.exact {
		out = append(out, x)
	}
	slices.Sort(out)
	return out
}
