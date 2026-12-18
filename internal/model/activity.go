package model

import (
	"strconv"

	"github.com/tirante-dev/gascurve/internal/activity"
)

// Activity is what the chain's transactions did and bid lately. Minute covers the 60 seconds up to
// the head block and Hour the 60 minute buckets up to it. Either is null while a block behind it has
// no aggregated receipts.
type Activity struct {
	// CollectTips is whether the chain charges priority fees now, null until the collector has read it.
	CollectTips *bool           `json:"collectTips"`
	Minute      *ActivityWindow `json:"minute"`
	Hour        *ActivityWindow `json:"hour"`
	// HourSince is when the data behind Hour starts, which is later than an hour ago while a collector
	// has not been running that long. Null with Hour.
	HourSince *string `json:"hourSince"`
	// TopContracts are the hour's leaders by tips received.
	TopContracts []ContractActivity `json:"topContracts"`
}

// ActivityWindow aggregates the transactions of a window, ArbOS internal ones excluded. Tips are paid
// on compute gas only and come on top of the base fee.
type ActivityWindow struct {
	Txs    uint64 `json:"txs"`
	Failed uint64 `json:"failed"`
	// Tipped transactions paid above the base fee. TippedFailed ones paid and then reverted.
	Tipped       uint64 `json:"tipped"`
	TippedFailed uint64 `json:"tippedFailed"`
	Creates      uint64 `json:"creates"`
	// Senders and Tippers are distinct wallets, exact up to 256 and within about 2.3% above.
	Senders uint64 `json:"senders"`
	Tippers uint64 `json:"tippers"`
	// FeesWei is everything paid, tips included, unlike the feesWei of a SeriesPoint.
	FeesWei       string `json:"feesWei"`
	TipsWei       string `json:"tipsWei"`
	FailedTipsWei string `json:"failedTipsWei"`
	SwapTipsWei   string `json:"swapTipsWei"`
	// TipPrice is over tipping transactions, in wei per gas. Null when none tipped.
	TipPrice *TipPrice `json:"tipPrice"`
	// MedianTipWei is the whole tip of the median tipping transaction, MedianFeeWei the whole fee of
	// the median transaction.
	MedianTipWei *string `json:"medianTipWei"`
	MedianFeeWei *string `json:"medianFeeWei"`
}

// TipPrice is the distribution of tips in wei per gas. Percentiles are within about 1.6%, Max is exact.
type TipPrice struct {
	P25 string `json:"p25"`
	P50 string `json:"p50"`
	P75 string `json:"p75"`
	P90 string `json:"p90"`
	P99 string `json:"p99"`
	Max string `json:"max"`
}

// ContractActivity is what the transactions sent to one address did. Address is null for the contract
// creations taken together.
type ContractActivity struct {
	Address *string `json:"address"`
	Txs     uint64  `json:"txs"`
	Tipped  uint64  `json:"tipped"`
	GasUsed uint64  `json:"gasUsed"`
	TipsWei string  `json:"tipsWei"`
}

// FastFeed is the sequencer feed's ticket sale. Amounts are in the smallest unit of Token.
type FastFeed struct {
	Contract     string `json:"contract"`
	Token        string `json:"token"`
	Decimals     int    `json:"decimals"`
	Round        uint64 `json:"round"`
	RoundEndAt   string `json:"roundEndAt"`
	RoundSeconds uint64 `json:"roundSeconds"`
	// Price is per ticket in the round in progress. It moves each round toward selling RoundTarget.
	Price       string `json:"price"`
	RoundSold   uint64 `json:"roundSold"`
	RoundTarget uint64 `json:"roundTarget"`
	RoundMax    uint64 `json:"roundMax"`
	// The totals cover every sale since the contract was deployed, null until the scan has reached the
	// head once.
	Totals *FastFeedTotals `json:"totals"`
}

// FastFeedTotals sums recorded ticket sales. DayRevenue covers the last 24 hours.
type FastFeedTotals struct {
	Tickets    uint64 `json:"tickets"`
	Buyers     uint64 `json:"buyers"`
	Revenue    string `json:"revenue"`
	DayRevenue string `json:"dayRevenue"`
}

// BlockActivity is the part of a BlockPoint that comes from its transactions.
type BlockActivity struct {
	Txs    uint64 `json:"txs"`
	Failed uint64 `json:"failed"`
	Tipped uint64 `json:"tipped"`
	// TipsWei is the sum of tips and TipMax the highest one per gas.
	TipsWei string `json:"tipsWei"`
	TipMax  string `json:"tipMax"`
}

// LiveActivity is what the collector checkpoints each tick for /live to serve.
type LiveActivity struct {
	Activity *Activity `json:"activity"`
	FastFeed *FastFeed `json:"fastFeed"`
}

// BlockActivityOf renders a block's record, null when its receipts were not aggregated.
func BlockActivityOf(r *activity.Record) *BlockActivity {
	if r == nil {
		return nil
	}
	return &BlockActivity{Txs: r.Txs, Failed: r.Failed, Tipped: r.Tipped, TipsWei: r.TipWei.String(), TipMax: strconv.FormatUint(r.TipMax, 10)}
}
