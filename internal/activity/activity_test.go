package activity

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

func addr(n uint64) Address {
	var a Address
	binary.BigEndian.PutUint64(a[12:], n)
	return a
}

func randomTx(r *rand.Rand) Tx {
	base := uint64(20_000_000)
	t := Tx{
		From: addr(r.Uint64N(2000)), To: addr(1_000_000 + r.Uint64N(300)), GasUsed: 21_000 + r.Uint64N(2_000_000), PosterGas: r.Uint64N(20_000),
		BaseFee: base, GasPrice: base, Swap: r.IntN(2) == 0, Failed: r.IntN(10) == 0,
	}
	if r.IntN(20) == 0 {
		t.Create, t.To = true, Address{}
	}
	if r.IntN(3) == 0 {
		t.GasPrice += r.Uint64N(5_000_000_000)
	}
	return t
}

func encode(t *testing.T, r *Record) []byte {
	t.Helper()
	b, err := r.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAddCountsTipsOnComputeGas(t *testing.T) {
	r := New()
	r.Add(Tx{From: addr(1), To: addr(9), GasUsed: 100, PosterGas: 10, BaseFee: 20, GasPrice: 25, Swap: true})
	r.Add(Tx{From: addr(1), To: addr(9), GasUsed: 50, BaseFee: 20, GasPrice: 30, Failed: true})
	r.Add(Tx{From: addr(2), Create: true, GasUsed: 10, BaseFee: 20, GasPrice: 21})
	r.Add(Tx{From: addr(3), To: addr(8), GasUsed: 1000, BaseFee: 20, GasPrice: 20, Failed: true})
	if r.Txs != 4 || r.Failed != 2 || r.Tipped != 3 || r.TippedFailed != 1 || r.Creates != 1 || r.TipMax != 10 {
		t.Fatalf("counts: %+v", r)
	}
	for name, c := range map[string]struct {
		got  *big.Int
		want int64
	}{
		"tips": {r.TipWei, 450 + 500 + 10}, "failed": {r.FailedTipWei, 500}, "swap": {r.SwapTipWei, 450}, "create": {r.CreateTipWei, 10},
		"fees": {r.FeeWei, 2500 + 1500 + 210 + 20000},
	} {
		if c.got.Int64() != c.want {
			t.Errorf("%s: %s, want %d", name, c.got, c.want)
		}
	}
	if r.Senders.Count() != 3 || r.Tippers.Count() != 2 {
		t.Fatalf("wallets: %d %d", r.Senders.Count(), r.Tippers.Count())
	}
	if top := r.TopByTips(1); top[0].Address != addr(9) || top[0].Tipped != 2 || top[0].TipWei.Int64() != 950 {
		t.Fatalf("top by tips: %+v", top)
	}
	if top := r.TopByGas(5); len(top) != 3 || top[0].Address != addr(8) {
		t.Fatalf("top by gas: %+v", top)
	}
	// Poster gas above the gas used cannot turn the tip negative.
	r = New()
	r.Add(Tx{GasUsed: 5, PosterGas: 6, BaseFee: 1, GasPrice: 2})
	if r.TipWei.Sign() != 0 {
		t.Fatalf("tip %s", r.TipWei)
	}
}

func TestMergeEqualsAddingEverything(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	all, parts := New(), []*Record{New(), New(), New()}
	for i := range 5000 {
		tx := randomTx(rng)
		all.Add(tx)
		parts[min(i/40, 2)].Add(tx)
	}
	merged := New()
	for _, p := range parts {
		before := encode(t, p)
		merged.Merge(p)
		if !bytes.Equal(before, encode(t, p)) {
			t.Fatal("merge changed its argument")
		}
	}
	if !bytes.Equal(encode(t, all), encode(t, merged)) {
		t.Fatal("merging parts differs from adding every transaction to one record")
	}
}

func TestCodecRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{0, 1, 5, 3000} {
		r := New()
		for range n {
			r.Add(randomTx(rng))
		}
		raw := encode(t, r)
		got, err := Decode(raw)
		if err != nil {
			t.Fatalf("%d txs: %v", n, err)
		}
		if !bytes.Equal(raw, encode(t, got)) {
			t.Fatalf("%d txs do not round trip", n)
		}
		if got.Senders.Count() != r.Senders.Count() || got.TipWei.Cmp(r.TipWei) != 0 {
			t.Fatalf("%d txs decode differently", n)
		}
		// No truncation of a record may decode, panic or hang.
		for cut := 0; cut < len(raw); cut += max(len(raw)/200, 1) {
			if _, err := Decode(raw[:cut]); err == nil {
				t.Fatalf("%d txs cut to %d of %d bytes decoded", n, cut, len(raw))
			}
		}
	}
}

func TestDecodeRejectsCorruptRecords(t *testing.T) {
	empty := encode(t, New())
	counts := slices.Clone(empty[:7])
	for name, raw := range map[string][]byte{
		"unknown format": {9, 1},
		"trailing bytes": append(slices.Clone(empty), 0),
		"huge amount":    append(slices.Clone(counts), 0xff, 0x7f),
		"bad slot":       append(slices.Clone(counts), 0, 0, 0, 0, 0, 1, 0xff, 0xff, 0x7f, 1),
		"bad deflate":    {formatPacked, 0xff, 0xff},
	} {
		if _, err := Decode(raw); err == nil {
			t.Errorf("%s decoded", name)
		}
	}
}

func TestHistQuantiles(t *testing.T) {
	if _, ok := (Hist{}).Quantile(50); ok {
		t.Fatal("an empty histogram has no quantile")
	}
	rng := rand.New(rand.NewPCG(5, 6))
	h, values := Hist{}, make([]uint64, 0, 20_000)
	for range 20_000 {
		v := rng.Uint64() >> rng.IntN(64)
		values = append(values, v)
		h.Add(v)
	}
	slices.Sort(values)
	for _, p := range []uint64{0, 1, 25, 50, 90, 99, 100} {
		want := values[max((uint64(len(values))*p+99)/100, 1)-1]
		got, _ := h.Quantile(p)
		if diff := math.Abs(float64(got)-float64(want)) / max(float64(want), 1); diff > 0.016 {
			t.Errorf("p%d: %d, want %d (%.2f%% off)", p, got, want, 100*diff)
		}
	}
	for _, v := range []uint64{0, 1, 63, 64, 65, 127, 128, 1 << 40, math.MaxUint64} {
		if s := slotOf(v); s > maxSlot || slotOf(slotValue(s)) != s {
			t.Errorf("%d: slot %d holds %d, which belongs to slot %d", v, s, slotValue(s), slotOf(slotValue(s)))
		}
	}
}

func TestSketchCounts(t *testing.T) {
	for _, n := range []uint64{0, 1, 256, 257, 1000, 5000, 50_000, 500_000} {
		var s Sketch
		for i := range n {
			s.Add(addr(i))
			s.Add(addr(i))
		}
		got := s.Count()
		if n <= exactLimit && got != n {
			t.Errorf("%d wallets counted as %d", n, got)
		}
		if diff := math.Abs(float64(got)-float64(n)) / max(float64(n), 1); diff > 0.07 {
			t.Errorf("%d wallets estimated as %d", n, got)
		}
	}
}

func TestTrimKeepsTheLeadersAndTheTotals(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	r := New()
	for range 5000 {
		r.Add(randomTx(rng))
	}
	tips, gas, total := r.TopByTips(20), r.TopByGas(20), new(big.Int).Set(r.TipWei)
	r.Trim(20)
	if n := len(r.Contracts); n < 20 || n > 40 {
		t.Fatalf("%d contracts kept", n)
	}
	if !slices.EqualFunc(tips, r.TopByTips(20), sameContract) || !slices.EqualFunc(gas, r.TopByGas(20), sameContract) || r.TipWei.Cmp(total) != 0 {
		t.Fatal("trimming moved a leader or a total")
	}
	before := len(r.Contracts)
	r.Trim(before)
	if len(r.Contracts) != before {
		t.Fatal("trimmed a record already within the limit")
	}
}

func sameContract(a, b RankedContract) bool {
	return a.Address == b.Address && a.Gas == b.Gas && a.TipWei.Cmp(b.TipWei) == 0
}

func TestSaturates(t *testing.T) {
	r := New()
	r.Add(Tx{GasUsed: math.MaxUint64, GasPrice: math.MaxUint64})
	if v, _ := r.FeePaid.Quantile(50); slotOf(v) != maxSlot {
		t.Fatalf("a fee past 64 bits fell in slot %d", slotOf(v))
	}
}

// BenchmarkTick is the work one live tick does: ten blocks a second for a minute and an hour of minutes.
func BenchmarkTick(b *testing.B) {
	rng := rand.New(rand.NewPCG(9, 10))
	block, minute := New(), New()
	for i := range 3000 {
		if i < 5 {
			block.Add(randomTx(rng))
		}
		minute.Add(randomTx(rng))
	}
	minute.Trim(200)
	rawBlock, _ := block.Encode()
	rawMinute, _ := minute.Encode()
	b.ReportMetric(float64(len(rawBlock)), "blockB")
	b.ReportMetric(float64(len(rawMinute)), "minuteB")
	for b.Loop() {
		out := New()
		for range 600 {
			r, _ := Decode(rawBlock)
			out.Merge(r)
		}
		for range 60 {
			r, _ := Decode(rawMinute)
			out.Merge(r)
		}
	}
}
