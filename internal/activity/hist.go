package activity

import (
	"math/bits"
	"slices"
)

// The histogram is log-linear: values below linearLimit have a slot each, and every power of two above
// is cut into subSlots, so a quantile is within about 1.6% of the true value at any magnitude.
const (
	linearLimit = 64
	subBits     = 5
	subSlots    = 1 << subBits
	firstExp    = 6
	// maxSlot is the slot of the largest uint64. A decoded record naming a higher one is corrupt.
	maxSlot = linearLimit + (64-firstExp)*subSlots - 1
)

// Hist counts values by slot. It merges exactly: the histogram of two sets is the sum of theirs, so a
// percentile over a month is as good as one over a minute.
type Hist map[uint16]uint64

func slotOf(v uint64) uint16 {
	if v < linearLimit {
		return uint16(v)
	}
	e := bits.Len64(v) - 1
	return uint16(linearLimit + (e-firstExp)*subSlots + int(v>>(e-subBits))&(subSlots-1))
}

// slotValue is the middle of a slot.
func slotValue(slot uint16) uint64 {
	if slot < linearLimit {
		return uint64(slot)
	}
	s := int(slot) - linearLimit
	e := s/subSlots + firstExp
	width := uint64(1) << (e - subBits)
	return uint64(1)<<e + uint64(s%subSlots)*width + width/2
}

// Add counts one value.
func (h Hist) Add(v uint64) { h[slotOf(v)]++ }

// Merge adds every count of o.
func (h Hist) Merge(o Hist) {
	for slot, n := range o {
		h[slot] += n
	}
}

// Count is how many values were added.
func (h Hist) Count() uint64 {
	var n uint64
	for _, c := range h {
		n += c
	}
	return n
}

// Quantile returns the value at percent p of the distribution (nearest rank), false when it is empty.
func (h Hist) Quantile(p uint64) (uint64, bool) {
	total := h.Count()
	if total == 0 {
		return 0, false
	}
	rank := max((total*min(p, 100)+99)/100, 1)
	var seen uint64
	slots := h.slots()
	for _, slot := range slots {
		seen += h[slot]
		if seen >= rank {
			return slotValue(slot), true
		}
	}
	return slotValue(slots[len(slots)-1]), true
}

func (h Hist) slots() []uint16 {
	out := make([]uint16, 0, len(h))
	for slot := range h {
		out = append(out, slot)
	}
	slices.Sort(out)
	return out
}
