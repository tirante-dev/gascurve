package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/model"
	"github.com/tirante-dev/gascurve/internal/nitro"
)

const (
	// liveContracts is how many contracts a tick carries. The whole payload has to fit the 8,000 bytes
	// Postgres allows a notification.
	liveContracts = 5
	liveMinutes   = 60
)

// fastFeedState is what the slow loop last read of the ticket sale.
type fastFeedState struct {
	round *nitro.FastFeedRound
	// scanned says the purchase history has reached the head once, so its totals are totals.
	scanned bool
}

// sampleTips reads whether the chain charges priority fees.
func (f *Follower) sampleTips(ctx context.Context) error {
	on, err := f.rpc.CollectsTips(ctx)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.collectTips = &on
	f.mu.Unlock()
	return nil
}

// sampleFastFeed reads the ticket round in progress.
func (f *Follower) sampleFastFeed(ctx context.Context) error {
	contract, ok := nitro.FastFeedContracts[f.chainID]
	if !ok {
		return nil
	}
	round, err := f.rpc.FastFeedRound(ctx, contract.Address)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.fastFeed.round = round
	f.mu.Unlock()
	return nil
}

func (f *Follower) scanFastFeed(ctx context.Context) error {
	contract, ok := nitro.FastFeedContracts[f.chainID]
	if !ok {
		return nil
	}
	done, err := f.scanTickets(ctx, contract)
	if err != nil || !done {
		return err
	}
	f.mu.Lock()
	f.fastFeed.scanned = true
	f.mu.Unlock()
	return nil
}

// scanTickets records purchase events up to the head and reports whether it got there. The live path
// records the same events as their blocks arrive; this covers history and any block it skipped.
func (f *Follower) scanTickets(ctx context.Context, contract nitro.FastFeedContract) (bool, error) {
	gen, err := f.generation(ctx, f.store)
	if err != nil {
		return false, err
	}
	head, err := f.currentHead(ctx)
	if err != nil {
		return false, err
	}
	from := contract.FirstBlock
	raw, ok, err := f.store.GetState(ctx, f.chainID, db.StateFastFeedCursor)
	if err != nil {
		return false, err
	}
	if ok {
		last, perr := strconv.ParseUint(raw, 10, 64)
		if perr != nil {
			return false, fmt.Errorf("fast feed cursor %q: %w", raw, perr)
		}
		from = last + 1
	}
	for chunks := 0; from <= head; chunks++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if chunks > 0 && f.deferredWait(&f.ticketScanDeferrals) {
			return false, nil
		}
		to := min(from+ownerLogChunk-1, head)
		rows, err := f.fetchTickets(ctx, contract.Address, from, to)
		if err != nil {
			return false, err
		}
		if err := f.withGeneration(ctx, gen, func(s db.Store) error {
			if err := s.InsertTicketPurchases(ctx, rows); err != nil {
				return err
			}
			return s.SetState(ctx, f.chainID, db.StateFastFeedCursor, strconv.FormatUint(to, 10))
		}); err != nil {
			return false, err
		}
		from = to + 1
	}
	return true, nil
}

func (f *Follower) fetchTickets(ctx context.Context, contract string, from, to uint64) ([]db.TicketPurchase, error) {
	logs, err := f.rpc.TicketLogs(ctx, contract, from, to)
	if err != nil {
		return nil, fmt.Errorf("ticket logs %d..%d: %w", from, to, err)
	}
	rows := make([]db.TicketPurchase, 0, len(logs))
	for _, l := range logs {
		p, err := nitro.DecodeTicketPurchase(l)
		if err != nil {
			return nil, err
		}
		if p.Timestamp == 0 {
			h, err := f.rpc.HeaderByNumber(ctx, p.BlockNumber)
			if err != nil {
				return nil, fmt.Errorf("header %d: %w", p.BlockNumber, err)
			}
			p.Timestamp = h.Timestamp
		}
		rows = append(rows, ticketRow(f.chainID, *p))
	}
	return rows, nil
}

// ticketRows picks the purchases from the chain's own ticket contract out of freshly read blocks.
func ticketRows(chainID uint64, headers []nitro.Header) []db.TicketPurchase {
	contract, ok := nitro.FastFeedContracts[chainID]
	if !ok {
		return nil
	}
	var rows []db.TicketPurchase
	for _, h := range headers {
		for _, p := range h.Tickets {
			if strings.EqualFold(p.Contract, contract.Address) {
				p.Timestamp = h.Timestamp
				rows = append(rows, ticketRow(chainID, p))
			}
		}
	}
	return rows
}

func ticketRow(chainID uint64, p nitro.TicketPurchase) db.TicketPurchase {
	return db.TicketPurchase{
		ChainID: chainID, BlockNumber: p.BlockNumber, LogIndex: p.LogIndex, TxHash: p.TxHash,
		TS: time.Unix(int64(p.Timestamp), 0).UTC(), Buyer: p.Buyer, Round: p.Round, Price: db.NewWei(p.Price), Tickets: p.Tickets,
	}
}

// attachActivity adds the activity windows and the ticket sale to a snapshot, and records them for
// /live, which must serve what the tick said.
func (f *Follower) attachActivity(ctx context.Context, s db.Store, snap *model.LiveSnapshot, headAt time.Time, tips *bool, feed fastFeedState) error {
	blocks, err := s.BlockActivity(ctx, f.chainID, headAt.Add(-time.Minute), headAt)
	if err != nil {
		return fmt.Errorf("minute activity: %w", err)
	}
	from := headAt.Truncate(time.Minute).Add(-(liveMinutes - 1) * time.Minute)
	minutes, err := s.ActivityBuckets(ctx, f.chainID, db.Resolution1m, from, headAt.Add(time.Second))
	if err != nil {
		return fmt.Errorf("hour activity: %w", err)
	}
	parts := make([]db.Activity, len(minutes))
	for i, m := range minutes {
		parts[i] = m.Activity
	}
	hour := db.MergeActivity(parts...)
	snap.Activity = &model.Activity{
		CollectTips: tips, Minute: activityWindow(db.MergeActivity(blocks...).Record), Hour: activityWindow(hour.Record),
		TopContracts: topContracts(hour.Record),
	}
	if len(minutes) > 0 && hour.Record != nil {
		since := minutes[0].Start.UTC().Format(time.RFC3339)
		snap.Activity.HourSince = &since
	}
	if snap.FastFeed, err = f.fastFeedModel(ctx, s, headAt, feed); err != nil {
		return fmt.Errorf("ticket totals: %w", err)
	}
	raw, err := json.Marshal(model.LiveActivity{Activity: snap.Activity, FastFeed: snap.FastFeed})
	if err != nil {
		return err
	}
	return s.SetState(ctx, f.chainID, db.StateLiveActivity, string(raw))
}

func activityWindow(r *activity.Record) *model.ActivityWindow {
	if r == nil {
		return nil
	}
	w := &model.ActivityWindow{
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
		w.TipPrice = &model.TipPrice{P25: at(25), P50: at(50), P75: at(75), P90: at(90), P99: at(99), Max: strconv.FormatUint(r.TipMax, 10)}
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

func topContracts(r *activity.Record) []model.ContractActivity {
	out := []model.ContractActivity{}
	if r == nil {
		return out
	}
	for _, c := range r.TopByTips(liveContracts) {
		if c.TipWei.Sign() == 0 {
			break
		}
		m := model.ContractActivity{Txs: c.Txs, Tipped: c.Tipped, GasUsed: c.Gas, TipsWei: c.TipWei.String()}
		if c.Address != (activity.Address{}) {
			a := nitro.EncodeHex(c.Address[:])
			m.Address = &a
		}
		out = append(out, m)
	}
	return out
}

// fastFeedModel joins the round the slow loop read with the purchases recorded since, so a sale shows
// on the tick that carries its block rather than at the next slow read.
func (f *Follower) fastFeedModel(ctx context.Context, s db.Store, headAt time.Time, feed fastFeedState) (*model.FastFeed, error) {
	contract, ok := nitro.FastFeedContracts[f.chainID]
	if !ok || feed.round == nil {
		return nil, nil
	}
	r := feed.round
	t, err := s.TicketTotals(ctx, f.chainID, r.Number, headAt.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	out := &model.FastFeed{
		Contract: contract.Address, Token: contract.Token, Decimals: contract.Decimals,
		Round: r.Number, RoundEndAt: time.Unix(int64(r.End), 0).UTC().Format(time.RFC3339), RoundSeconds: r.Duration,
		Price: weiString(r.Price), RoundSold: max(r.Sold, t.RoundTickets), RoundTarget: r.Target, RoundMax: r.Max,
	}
	if feed.scanned {
		out.Totals = &model.FastFeedTotals{Tickets: t.Tickets, Buyers: t.Buyers, Revenue: t.Revenue.String(), DayRevenue: t.DayRevenue.String()}
	}
	return out, nil
}
