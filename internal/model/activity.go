package model

import (
	"encoding/hex"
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
	// HoldersEndAt is when the round opens to everyone: before it only the last round's holders can buy.
	HoldersEndAt string `json:"holdersEndAt"`
	// NextPrice is what the next round charges if nothing more sells, its lowest possible price, and
	// NextPriceMax what it charges if the round sells out. Null while the owner has a change queued.
	NextPrice    *string `json:"nextPrice"`
	NextPriceMax *string `json:"nextPriceMax"`
	UpdateQueued bool    `json:"updateQueued"`
	// Active is the tickets giving access now: a round's tickets admit during the round after it.
	// Null until the scan has reached the head once.
	Active *FastFeedSeats `json:"active"`
	// Recent is the newest sales, newest first.
	Recent []TicketSale `json:"recent"`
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

// FastFeedSeats is the tickets of one round and how many addresses hold them.
type FastFeedSeats struct {
	Tickets uint64 `json:"tickets"`
	Buyers  uint64 `json:"buyers"`
}

// TicketSale is one purchase. Wanted is what the buyer asked for, null until its log is read again.
type TicketSale struct {
	At       string  `json:"at"`
	TxHash   string  `json:"txHash"`
	LogIndex uint64  `json:"logIndex"`
	Buyer    string  `json:"buyer"`
	Round    uint64  `json:"round"`
	Price    string  `json:"price"`
	Tickets  uint64  `json:"tickets"`
	Wanted   *uint64 `json:"wanted"`
}

// FastFeedSeries is the ticket history of a range. FastFeed is null on a chain without a ticket
// contract and until its sales scan has reached the head once.
type FastFeedSeries struct {
	Range    string           `json:"range"`
	FastFeed *FastFeedHistory `json:"fastFeed"`
}

// FastFeedHistory covers whole rounds, FirstRound through LastRound. Extended says the range held too
// few rounds to chart, so it reaches further back.
type FastFeedHistory struct {
	Token        string        `json:"token"`
	Decimals     int           `json:"decimals"`
	FirstRound   uint64        `json:"firstRound"`
	LastRound    uint64        `json:"lastRound"`
	RoundSeconds uint64        `json:"roundSeconds"`
	Extended     bool          `json:"extended"`
	Points       []RoundPoint  `json:"points"`
	Total        RoundTotals   `json:"total"`
	TopBuyers    []TicketBuyer `json:"topBuyers"`
	SeatCosts    []SeatCost    `json:"seatCosts"`
	Recent       []TicketSale  `json:"recent"`
}

// RoundPoint is Rounds consecutive rounds, starting with Round at T. Every count is a sum over them, so
// Buyers counts an address once a round. Prices are null when none of them had a sale.
type RoundPoint struct {
	Round    uint64  `json:"round"`
	Rounds   uint64  `json:"rounds"`
	T        int64   `json:"t"`
	Tickets  uint64  `json:"tickets"`
	Buyers   uint64  `json:"buyers"`
	Renewed  uint64  `json:"renewed"`
	PriceMin *string `json:"priceMin"`
	PriceMax *string `json:"priceMax"`
	Revenue  string  `json:"revenue"`
}

// RoundTotals sums the rounds of a history. Renewed is the tickets bought by holders of the round
// before, up to the number they held. Wanted and Keys are null until every sale's log has been read again.
type RoundTotals struct {
	Rounds    uint64  `json:"rounds"`
	Tickets   uint64  `json:"tickets"`
	Revenue   string  `json:"revenue"`
	Renewed   uint64  `json:"renewed"`
	Buyers    uint64  `json:"buyers"`
	NewBuyers uint64  `json:"newBuyers"`
	Wanted    *uint64 `json:"wanted"`
	Keys      *uint64 `json:"keys"`
}

// TicketBuyer is one address's purchases over a history.
type TicketBuyer struct {
	Address   string `json:"address"`
	Tickets   uint64 `json:"tickets"`
	Rounds    uint64 `json:"rounds"`
	Spent     string `json:"spent"`
	LastRound uint64 `json:"lastRound"`
}

// SeatCost is what one ticket in each of the last Rounds finished rounds cost. Priced counts the rounds
// with a sale, the only ones whose price is known and summed.
type SeatCost struct {
	Seconds uint64 `json:"seconds"`
	Rounds  uint64 `json:"rounds"`
	Priced  uint64 `json:"priced"`
	Cost    string `json:"cost"`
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

// ActivityWindowOf describes a record, nil for an unknown one.
func ActivityWindowOf(r *activity.Record) *ActivityWindow {
	if r == nil {
		return nil
	}
	w := &ActivityWindow{
		Txs: r.Txs, Failed: r.Failed, Tipped: r.Tipped, TippedFailed: r.TippedFailed, Creates: r.Creates,
		Senders: r.Senders.Count(), Tippers: r.Tippers.Count(),
		FeesWei: r.FeeWei.String(), TipsWei: r.TipWei.String(), FailedTipsWei: r.FailedTipWei.String(), SwapTipsWei: r.SwapTipWei.String(),
		MedianTipWei: quantile(r.TipPaid, 50), MedianFeeWei: quantile(r.FeePaid, 50),
	}
	if r.Tipped > 0 {
		at := func(p uint64) string {
			v, _ := r.TipPrice.Quantile(p)
			return strconv.FormatUint(min(v, r.TipMax), 10)
		}
		w.TipPrice = &TipPrice{P25: at(25), P50: at(50), P75: at(75), P90: at(90), P99: at(99), Max: strconv.FormatUint(r.TipMax, 10)}
	}
	return w
}

func quantile(h activity.Hist, p uint64) *string {
	v, ok := h.Quantile(p)
	if !ok {
		return nil
	}
	s := strconv.FormatUint(v, 10)
	return &s
}

// TopContracts lists up to n leaders by tips received, stopping at the first that received none.
func TopContracts(r *activity.Record, n int) []ContractActivity {
	out := []ContractActivity{}
	if r == nil {
		return out
	}
	for _, c := range r.TopByTips(n) {
		if c.TipWei.Sign() == 0 {
			break
		}
		m := ContractActivity{Txs: c.Txs, Tipped: c.Tipped, GasUsed: c.Gas, TipsWei: c.TipWei.String()}
		if c.Address != (activity.Address{}) {
			a := "0x" + hex.EncodeToString(c.Address[:])
			m.Address = &a
		}
		out = append(out, m)
	}
	return out
}

// ActivitySeries is the activity history of a range. Totals and TopContracts cover the points whose
// activity is known, KnownBlocks of Blocks, so a range with gaps reads as partial rather than low.
type ActivitySeries struct {
	Range        string             `json:"range"`
	Resolution   string             `json:"resolution"`
	Step         int64              `json:"step"`
	Start        int64              `json:"start"`
	End          int64              `json:"end"`
	Points       []ActivityPoint    `json:"points"`
	Total        *ActivityWindow    `json:"total"`
	Blocks       int64              `json:"blocks"`
	KnownBlocks  int64              `json:"knownBlocks"`
	TopContracts []ContractActivity `json:"topContracts"`
	// FastFeed is null on a chain without a ticket contract.
	FastFeed *TicketSeries `json:"fastFeed"`
}

// ActivityPoint is one step. Activity is null when a block in it has no aggregated receipts.
type ActivityPoint struct {
	T        int64           `json:"t"`
	Blocks   int64           `json:"blocks"`
	Activity *ActivityWindow `json:"activity"`
}

// TicketSeries is the Fast Feed sales of a range, one point per step with a sale.
type TicketSeries struct {
	Token    string        `json:"token"`
	Decimals int           `json:"decimals"`
	Points   []TicketPoint `json:"points"`
}

// TicketPoint is the sales of one step, in the smallest unit of the token.
type TicketPoint struct {
	T        int64  `json:"t"`
	Tickets  uint64 `json:"tickets"`
	Buyers   uint64 `json:"buyers"`
	Revenue  string `json:"revenue"`
	PriceMin string `json:"priceMin"`
	PriceMax string `json:"priceMax"`
}
