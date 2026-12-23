package collector

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/model"
	"github.com/tirante-dev/gascurve/internal/nitro"
)

const (
	// liveContracts is how many contracts a tick carries. The whole payload has to fit the 8,000 bytes
	// Postgres allows a notification.
	liveContracts = 5
	liveMinutes   = 60
	// liveSales is how many ticket purchases a tick carries, under the same limit.
	liveSales = 4
	// roundReadDelay lets the head pass a ticket round's end before the next round is read.
	roundReadDelay = 5 * time.Second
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

// waitSlow waits out the slow interval, waking once to read the next ticket round if the current one ends
// first. Most tickets sell in a round's first minutes, which would otherwise show under the old round.
func (f *Follower) waitSlow(ctx context.Context) error {
	left := f.cfg.SlowInterval
	f.mu.Lock()
	round := f.fastFeed.round
	f.mu.Unlock()
	if round != nil {
		wait := time.Unix(int64(round.End), 0).Add(roundReadDelay).Sub(f.now())
		if wait > 0 && wait < left {
			if err := f.sleep(ctx, wait); err != nil {
				return err
			}
			left -= wait
			if err := f.sampleFastFeed(ctx); err != nil {
				f.log.Warn("reading the next fast feed round failed", "err", err.Error())
			}
		}
	}
	return f.sleep(ctx, left)
}

// sampleFastFeed reads the ticket round in progress.
func (f *Follower) sampleFastFeed(ctx context.Context) error {
	contract, ok := nitro.FastFeedContracts[f.chainID]
	if !ok {
		return nil
	}
	head, err := f.currentHead(ctx)
	if err != nil {
		return err
	}
	round, err := f.rpc.FastFeedRound(ctx, contract.Address, head)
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
	return f.completeTickets(ctx, contract)
}

// completeTickets reads again the logs of purchases stored before orders' wanted tickets and keys were
// kept. A purchase its logs no longer hold is passed over until the next start.
func (f *Follower) completeTickets(ctx context.Context, contract nitro.FastFeedContract) error {
	gen, err := f.generation(ctx, f.store)
	if err != nil {
		return err
	}
	for chunks := 0; ; chunks++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if chunks > 0 && f.deferredWait(&f.ticketScanDeferrals) {
			return nil
		}
		from, ok, err := f.store.IncompleteTicket(ctx, f.chainID, f.ticketsReread)
		if err != nil || !ok {
			return err
		}
		head, err := f.currentHead(ctx)
		if err != nil || from > head {
			return err
		}
		to := min(from+ownerLogChunk-1, head)
		rows, err := f.fetchTickets(ctx, contract.Address, from, to)
		if err != nil {
			return err
		}
		if err := f.withGeneration(ctx, gen, func(s db.Store) error { return s.InsertTicketPurchases(ctx, rows) }); err != nil {
			return err
		}
		f.ticketsReread = to + 1
	}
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
	if len(logs) == 0 {
		return rows, nil
	}
	// Not every endpoint dates its logs. Purchases read again already have theirs, which saves a header call each.
	times, err := f.store.TicketTimes(ctx, f.chainID, from, to)
	if err != nil {
		return nil, fmt.Errorf("ticket times: %w", err)
	}
	for _, l := range logs {
		p, err := nitro.DecodeTicketPurchase(l)
		if err != nil {
			return nil, err
		}
		if at, ok := times[p.BlockNumber]; ok && p.Timestamp == 0 {
			p.Timestamp = uint64(at.Unix())
		}
		if p.Timestamp == 0 {
			h, err := f.rpc.HeaderByNumber(ctx, p.BlockNumber)
			if err != nil {
				return nil, fmt.Errorf("header %d: %w", p.BlockNumber, err)
			}
			p.Timestamp = h.Timestamp
			times[p.BlockNumber] = time.Unix(int64(h.Timestamp), 0)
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
		Wanted: sql.NullInt64{Int64: int64(min(p.Wanted, math.MaxInt32)), Valid: true}, KeyHash: sql.NullString{String: p.KeyHash, Valid: true},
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
		CollectTips: tips, Minute: model.ActivityWindowOf(db.MergeActivity(blocks...).Record), Hour: model.ActivityWindowOf(hour.Record),
		TopContracts: model.TopContracts(hour.Record, liveContracts),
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
	recent, err := s.RecentTickets(ctx, f.chainID, liveSales)
	if err != nil {
		return nil, err
	}
	sold := max(r.Sold, t.RoundTickets)
	out := &model.FastFeed{
		Contract: contract.Address, Token: contract.Token, Decimals: contract.Decimals,
		Round: r.Number, RoundEndAt: time.Unix(int64(r.End), 0).UTC().Format(time.RFC3339), RoundSeconds: r.Duration,
		Price: weiString(r.Price), RoundSold: sold, RoundTarget: r.Target, RoundMax: r.Max,
		HoldersEndAt: time.Unix(int64(r.HoldersEnd), 0).UTC().Format(time.RFC3339), UpdateQueued: r.Queued,
		NextPrice: optWei(r.NextPrice(sold)), NextPriceMax: optWei(r.NextPrice(max(sold, r.Max))),
		Recent: make([]model.TicketSale, 0, len(recent)),
	}
	for i := range recent {
		out.Recent = append(out.Recent, recent[i].Sale(r.Max))
	}
	if feed.scanned {
		out.Active = &model.FastFeedSeats{Tickets: t.PrevTickets, Buyers: t.PrevBuyers}
		out.Totals = &model.FastFeedTotals{Tickets: t.Tickets, Buyers: t.Buyers, Revenue: t.Revenue.String(), DayRevenue: t.DayRevenue.String()}
	}
	return out, nil
}

func optWei(v *big.Int) *string {
	if v == nil {
		return nil
	}
	s := v.String()
	return &s
}
