package activity

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
)

// Leading byte of an encoded record. A packed body is the plain one deflated.
const (
	formatPlain  = 1
	formatPacked = 2
)

const (
	// packAbove is the plain size worth compressing: a block's record never is, a bucket's always is.
	packAbove = 1024
	// maxPlain bounds what a packed record may expand to, so a corrupt row cannot exhaust memory.
	maxPlain = 16 << 20
	// maxWeiBytes bounds a stored amount, far above the NUMERIC(40,0) the sums live in elsewhere.
	maxWeiBytes = 32
)

var errCorrupt = errors.New("activity: corrupt record")

// Encode renders a record for storage. Equal records encode to equal bytes.
func (r *Record) Encode() ([]byte, error) {
	b := []byte{formatPlain}
	for _, v := range []uint64{r.Txs, r.Failed, r.Creates, r.Tipped, r.TippedFailed, r.TipMax} {
		b = binary.AppendUvarint(b, v)
	}
	for _, v := range []*big.Int{r.FeeWei, r.TipWei, r.FailedTipWei, r.SwapTipWei, r.CreateTipWei} {
		b = appendWei(b, v)
	}
	for _, h := range []Hist{r.TipPrice, r.TipPaid, r.FeePaid} {
		b = appendHist(b, h)
	}
	b = appendSketch(b, &r.Senders)
	b = appendSketch(b, &r.Tippers)
	b = binary.AppendUvarint(b, uint64(len(r.Contracts)))
	addresses := make([]Address, 0, len(r.Contracts))
	for a := range r.Contracts {
		addresses = append(addresses, a)
	}
	slices.SortFunc(addresses, func(x, y Address) int { return bytes.Compare(x[:], y[:]) })
	for _, a := range addresses {
		c := r.Contracts[a]
		b = append(b, a[:]...)
		b = binary.AppendUvarint(b, c.Txs)
		b = binary.AppendUvarint(b, c.Tipped)
		b = binary.AppendUvarint(b, c.Gas)
		b = appendWei(b, c.TipWei)
	}
	if len(b) <= packAbove {
		return b, nil
	}
	var out bytes.Buffer
	out.WriteByte(formatPacked)
	w, err := flate.NewWriter(&out, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(b[1:]); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func appendWei(b []byte, v *big.Int) []byte {
	raw := v.Bytes()
	return append(binary.AppendUvarint(b, uint64(len(raw))), raw...)
}

func appendHist(b []byte, h Hist) []byte {
	b = binary.AppendUvarint(b, uint64(len(h)))
	for _, slot := range h.slots() {
		b = binary.AppendUvarint(b, uint64(slot))
		b = binary.AppendUvarint(b, h[slot])
	}
	return b
}

// A sketch is its hash count plus one and the hashes, or a zero and the registers.
func appendSketch(b []byte, s *Sketch) []byte {
	if s.regs != nil {
		return append(append(b, 0), s.regs...)
	}
	b = binary.AppendUvarint(b, uint64(len(s.exact))+1)
	for _, x := range s.hashes() {
		b = binary.BigEndian.AppendUint64(b, x)
	}
	return b
}

// Decode reads a record Encode wrote.
func Decode(raw []byte) (*Record, error) {
	if len(raw) == 0 {
		return nil, errCorrupt
	}
	body := raw[1:]
	switch raw[0] {
	case formatPlain:
	case formatPacked:
		plain, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(body)), maxPlain))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errCorrupt, err)
		}
		body = plain
	default:
		return nil, fmt.Errorf("%w: unknown format %d", errCorrupt, raw[0])
	}
	d := &decoder{b: body}
	r := New()
	for _, v := range []*uint64{&r.Txs, &r.Failed, &r.Creates, &r.Tipped, &r.TippedFailed, &r.TipMax} {
		*v = d.uvarint()
	}
	for _, v := range []**big.Int{&r.FeeWei, &r.TipWei, &r.FailedTipWei, &r.SwapTipWei, &r.CreateTipWei} {
		*v = d.wei()
	}
	for _, h := range []Hist{r.TipPrice, r.TipPaid, r.FeePaid} {
		d.hist(h)
	}
	d.sketch(&r.Senders)
	d.sketch(&r.Tippers)
	for n := d.uvarint(); n > 0 && !d.bad; n-- {
		var a Address
		copy(a[:], d.take(len(a)))
		r.Contracts[a] = Contract{Txs: d.uvarint(), Tipped: d.uvarint(), Gas: d.uvarint(), TipWei: d.wei()}
	}
	if d.bad || len(d.b) != 0 {
		return nil, errCorrupt
	}
	return r, nil
}

// decoder consumes a body. After the first bad read it answers zeros, so callers check bad once.
type decoder struct {
	b   []byte
	bad bool
}

func (d *decoder) uvarint() uint64 {
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.bad, d.b = true, nil
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *decoder) take(n int) []byte {
	if n > len(d.b) {
		d.bad, d.b = true, nil
		return nil
	}
	out := d.b[:n]
	d.b = d.b[n:]
	return out
}

func (d *decoder) wei() *big.Int {
	n := d.uvarint()
	if n > maxWeiBytes {
		d.bad, d.b = true, nil
		return new(big.Int)
	}
	return new(big.Int).SetBytes(d.take(int(n)))
}

func (d *decoder) hist(h Hist) {
	for n := d.uvarint(); n > 0 && !d.bad; n-- {
		slot, count := d.uvarint(), d.uvarint()
		if slot > maxSlot {
			d.bad, d.b = true, nil
			return
		}
		h[uint16(slot)] = count
	}
}

func (d *decoder) sketch(s *Sketch) {
	n := d.uvarint()
	if n == 0 && !d.bad {
		s.regs = slices.Clone(d.take(registers))
		return
	}
	for ; n > 1 && !d.bad; n-- {
		if x := d.take(8); x != nil {
			s.addHash(binary.BigEndian.Uint64(x))
		}
	}
}
