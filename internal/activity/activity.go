// Package activity aggregates what the transactions of a block did and paid: counts, priority fees,
// wallets and contracts. A Record is built from one block's receipts, and records merge, so the live
// window, a minute and a month are all the same arithmetic. It is pure: no I/O and no clock.
package activity

import (
	"bytes"
	"cmp"
	"math"
	"math/big"
	"slices"
)

// Tx is one transaction as its receipt describes it. Wei amounts per gas fit a uint64.
type Tx struct {
	From Address
	// To is the zero address for a contract creation.
	To      Address
	Create  bool
	Swap    bool
	Failed  bool
	GasUsed uint64
	// PosterGas is the part of GasUsed that pays for L1 data. No tip is charged on it.
	PosterGas uint64
	BaseFee   uint64
	// GasPrice is the receipt's effectiveGasPrice. Where a chain does not collect tips a receipt
	// reports the base fee whatever was bid, so the excess is always money that was really paid.
	GasPrice uint64
}

// Contract is what transactions sent to one address did.
type Contract struct {
	Txs    uint64
	Tipped uint64
	Gas    uint64
	TipWei *big.Int
}

// Record aggregates transactions. ArbOS internal transactions are not counted.
type Record struct {
	Txs          uint64
	Failed       uint64
	Creates      uint64
	Tipped       uint64
	TippedFailed uint64
	// TipMax is the highest tip, in wei per gas.
	TipMax uint64
	// FeeWei is everything the transactions paid, tips included.
	FeeWei *big.Int
	TipWei *big.Int
	// FailedTipWei, SwapTipWei and CreateTipWei are parts of TipWei and can overlap.
	FailedTipWei *big.Int
	SwapTipWei   *big.Int
	CreateTipWei *big.Int
	// TipPrice is the tip in wei per gas and TipPaid the whole tip in wei, both over tipping
	// transactions only. FeePaid is the whole fee in wei over every transaction.
	TipPrice  Hist
	TipPaid   Hist
	FeePaid   Hist
	Senders   Sketch
	Tippers   Sketch
	Contracts map[Address]Contract
}

// New returns an empty record.
func New() *Record {
	return &Record{
		FeeWei: new(big.Int), TipWei: new(big.Int), FailedTipWei: new(big.Int), SwapTipWei: new(big.Int), CreateTipWei: new(big.Int),
		TipPrice: Hist{}, TipPaid: Hist{}, FeePaid: Hist{}, Contracts: map[Address]Contract{},
	}
}

// Add folds one transaction in.
func (r *Record) Add(t Tx) {
	fee := mul(t.GasUsed, t.GasPrice)
	r.Txs++
	r.FeeWei.Add(r.FeeWei, fee)
	r.FeePaid.Add(saturate(fee))
	r.Senders.Add(t.From)
	if t.Failed {
		r.Failed++
	}
	if t.Create {
		r.Creates++
	}
	c := r.Contracts[t.To]
	if c.TipWei == nil {
		c.TipWei = new(big.Int)
	}
	c.Txs++
	c.Gas += t.GasUsed
	if t.GasPrice > t.BaseFee {
		price := t.GasPrice - t.BaseFee
		tip := mul(t.GasUsed-min(t.PosterGas, t.GasUsed), price)
		c.Tipped++
		c.TipWei.Add(c.TipWei, tip)
		r.Tipped++
		r.TipMax = max(r.TipMax, price)
		r.TipWei.Add(r.TipWei, tip)
		r.TipPrice.Add(price)
		r.TipPaid.Add(saturate(tip))
		r.Tippers.Add(t.From)
		if t.Failed {
			r.TippedFailed++
			r.FailedTipWei.Add(r.FailedTipWei, tip)
		}
		if t.Swap {
			r.SwapTipWei.Add(r.SwapTipWei, tip)
		}
		if t.Create {
			r.CreateTipWei.Add(r.CreateTipWei, tip)
		}
	}
	r.Contracts[t.To] = c
}

// Merge folds o in, leaving o unchanged.
func (r *Record) Merge(o *Record) {
	r.Txs += o.Txs
	r.Failed += o.Failed
	r.Creates += o.Creates
	r.Tipped += o.Tipped
	r.TippedFailed += o.TippedFailed
	r.TipMax = max(r.TipMax, o.TipMax)
	r.FeeWei.Add(r.FeeWei, o.FeeWei)
	r.TipWei.Add(r.TipWei, o.TipWei)
	r.FailedTipWei.Add(r.FailedTipWei, o.FailedTipWei)
	r.SwapTipWei.Add(r.SwapTipWei, o.SwapTipWei)
	r.CreateTipWei.Add(r.CreateTipWei, o.CreateTipWei)
	r.TipPrice.Merge(o.TipPrice)
	r.TipPaid.Merge(o.TipPaid)
	r.FeePaid.Merge(o.FeePaid)
	r.Senders.Merge(o.Senders)
	r.Tippers.Merge(o.Tippers)
	for a, c := range o.Contracts {
		sum := r.Contracts[a]
		if sum.TipWei == nil {
			sum.TipWei = new(big.Int)
		}
		sum.Txs += c.Txs
		sum.Tipped += c.Tipped
		sum.Gas += c.Gas
		sum.TipWei.Add(sum.TipWei, c.TipWei)
		r.Contracts[a] = sum
	}
}

// RankedContract is a contract with its address.
type RankedContract struct {
	Address Address
	Contract
}

// TopByTips returns up to n contracts by tips received, then by gas.
func (r *Record) TopByTips(n int) []RankedContract {
	return r.top(n, func(a, b RankedContract) int {
		return cmp.Or(b.TipWei.Cmp(a.TipWei), cmp.Compare(b.Gas, a.Gas))
	})
}

// TopByGas returns up to n contracts by gas used.
func (r *Record) TopByGas(n int) []RankedContract {
	return r.top(n, func(a, b RankedContract) int { return cmp.Compare(b.Gas, a.Gas) })
}

func (r *Record) top(n int, order func(a, b RankedContract) int) []RankedContract {
	out := make([]RankedContract, 0, len(r.Contracts))
	for a, c := range r.Contracts {
		out = append(out, RankedContract{Address: a, Contract: c})
	}
	slices.SortFunc(out, func(a, b RankedContract) int {
		return cmp.Or(order(a, b), bytes.Compare(a.Address[:], b.Address[:]))
	})
	return out[:min(n, len(out))]
}

// Trim keeps the n contracts leading by tips and the n leading by gas, which bounds a stored bucket.
// The totals are unaffected, so a share of them is still right; a contract that never ranks in any
// bucket can be undercounted in a longer range.
func (r *Record) Trim(n int) {
	if len(r.Contracts) <= n {
		return
	}
	kept := make(map[Address]Contract, 2*n)
	for _, c := range append(r.TopByTips(n), r.TopByGas(n)...) {
		kept[c.Address] = c.Contract
	}
	r.Contracts = kept
}

func mul(a, b uint64) *big.Int {
	return new(big.Int).Mul(new(big.Int).SetUint64(a), new(big.Int).SetUint64(b))
}

func saturate(v *big.Int) uint64 {
	if !v.IsUint64() {
		return math.MaxUint64
	}
	return v.Uint64()
}
