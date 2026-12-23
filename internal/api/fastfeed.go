package api

import (
	"context"
	"math/big"
	"net/http"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/model"
)

const (
	// minRounds is how far back a history always reaches: an hour of one-hour rounds is no chart.
	minRounds = 24
	// maxRoundPoints is the point count past which rounds are folded together.
	maxRoundPoints = 720
	topBuyers      = 10
	recentSales    = 20
	// Ranges past longRounds read many thousands of sales, so they are cached for longer.
	longRounds  = 7 * 24 * time.Hour
	cacheRounds = "public, max-age=60"
)

// seatWindows are the spans a continuously held ticket is priced over.
var seatWindows = []time.Duration{24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour}

func (s *Server) handleFastFeed(w http.ResponseWriter, r *http.Request) {
	n, ok := s.resolveNetwork(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("range")
	if raw == "" {
		raw = rangeDay
	}
	rng, ok := activityRanges[raw]
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "range must be one of "+rangeNames)
		return
	}
	out := &model.FastFeedSeries{Range: rng.name}
	err := s.store.WithSnapshotTx(r.Context(), func(store db.Store) error {
		var err error
		out.FastFeed, err = buildFastFeedHistory(r.Context(), store, n.ChainID, rng.duration, s.now())
		return err
	})
	if err != nil {
		s.internal(w, err)
		return
	}
	// The newest round is still selling whatever the range, so none is cached as long as finished history.
	cache := cacheHour
	if rng.duration == 0 || rng.duration > longRounds {
		cache = cacheRounds
	}
	writeJSON(w, http.StatusOK, cache, out)
}

// buildFastFeedHistory describes the rounds of a range through the one in progress. A zero duration is
// all of them. It works in whole rounds, so the first one is never a part of its sales.
func buildFastFeedHistory(ctx context.Context, store db.Store, chainID uint64, duration time.Duration, now time.Time) (*model.FastFeedHistory, error) {
	live, err := fastFeedContract(ctx, store, chainID)
	if err != nil || live == nil || live.RoundSeconds == 0 {
		return nil, err
	}
	end, err := time.Parse(time.RFC3339, live.RoundEndAt)
	if err != nil {
		return nil, err
	}
	since := time.Unix(0, 0)
	if duration > 0 {
		since = now.Add(-duration)
	}
	span, err := store.TicketSpan(ctx, chainID, since)
	if err != nil {
		return nil, err
	}
	from, last, extended := roundSpan(span, live.Round, duration, live.RoundSeconds)
	out := &model.FastFeedHistory{
		Token: live.Token, Decimals: live.Decimals, FirstRound: from, LastRound: last, RoundSeconds: live.RoundSeconds, Extended: extended,
		TopBuyers: []model.TicketBuyer{}, SeatCosts: []model.SeatCost{}, Recent: []model.TicketSale{},
	}
	rounds, err := store.TicketRounds(ctx, chainID, from, live.RoundMax)
	if err != nil {
		return nil, err
	}
	out.Total = roundTotals(rounds, last-from+1)
	seconds := int64(live.RoundSeconds)
	out.Points = roundPoints(rounds, from, last, end.Unix()+(int64(last-live.Round)-1)*seconds, seconds)
	if err := addBuyers(ctx, store, chainID, from, out); err != nil {
		return nil, err
	}
	if out.SeatCosts, err = seatCosts(ctx, store, chainID, live); err != nil {
		return nil, err
	}
	recent, err := store.RecentTickets(ctx, chainID, recentSales)
	if err != nil {
		return nil, err
	}
	for i := range recent {
		out.Recent = append(out.Recent, recent[i].Sale(live.RoundMax))
	}
	return out, nil
}

// roundSpan is the rounds [from, last] of a range, reaching back to minRounds of them where there were
// that many since the first sale. A sale can be recorded before its round is read, so last can be past
// current.
func roundSpan(span db.TicketSpan, current uint64, duration time.Duration, seconds uint64) (from, last uint64, extended bool) {
	if !span.First.Valid {
		return current, current, false
	}
	first := uint64(span.First.Int64)
	last = max(current, uint64(span.Last.Int64))
	if duration == 0 {
		return first, last, false
	}
	length := uint64(duration / time.Second)
	from = last - min((length+seconds-1)/seconds-1, last)
	if span.Since.Valid {
		from = min(uint64(span.Since.Int64), from)
	}
	from = max(from, first)
	if last-from+1 < minRounds && from > first {
		from, extended = first, true
		if last-first >= minRounds {
			from = last - minRounds + 1
		}
	}
	return from, last, extended
}

func roundTotals(rounds []db.TicketRound, count uint64) model.RoundTotals {
	out := model.RoundTotals{Rounds: count}
	revenue, wanted, known := new(big.Int), uint64(0), true
	for _, r := range rounds {
		out.Tickets += r.Tickets
		out.Renewed += r.Renewed
		revenue.Add(revenue, r.Revenue.BigInt())
		wanted += uint64(r.Wanted.Int64)
		known = known && r.Wanted.Valid
	}
	out.Revenue = revenue.String()
	if known {
		out.Wanted = &wanted
	}
	return out
}

// roundPoints lays rounds, ascending, over [from, last], a round without a sale included, and folds them
// into at most maxRoundPoints points. start is when round last began.
func roundPoints(rounds []db.TicketRound, from, last uint64, start, seconds int64) []model.RoundPoint {
	fold := (last-from)/maxRoundPoints + 1
	out := make([]model.RoundPoint, 0, (last-from)/fold+1)
	next := 0
	for lo := from; lo <= last; lo += fold {
		hi := min(lo+fold-1, last)
		p := model.RoundPoint{Round: lo, Rounds: hi - lo + 1, T: start - int64(last-lo)*seconds}
		revenue := new(big.Int)
		var low, high *big.Int
		for ; next < len(rounds) && rounds[next].Round <= hi; next++ {
			r := rounds[next]
			if low == nil {
				// The round length can have changed since, so a recorded sale places the point better than counting back.
				p.T = roundStart(r.FirstSale.Unix(), start, seconds) - int64(r.Round-lo)*seconds
			}
			price := r.Price.BigInt()
			if low == nil || price.Cmp(low) < 0 {
				low = price
			}
			if high == nil || price.Cmp(high) > 0 {
				high = price
			}
			p.Tickets += r.Tickets
			p.Buyers += r.Buyers
			p.Renewed += r.Renewed
			revenue.Add(revenue, r.Revenue.BigInt())
		}
		p.Revenue = revenue.String()
		if low != nil {
			lowest, highest := low.String(), high.String()
			p.PriceMin, p.PriceMax = &lowest, &highest
		}
		out = append(out, p)
	}
	// Rounds of another length do not share these boundaries, so what they place wrongly is kept in order.
	for i := len(out) - 2; i >= 0; i-- {
		if next := out[i+1].T; out[i].PriceMin == nil {
			out[i].T = next - int64(out[i].Rounds)*seconds
		} else {
			out[i].T = min(out[i].T, next-1)
		}
	}
	return out
}

// roundStart is the round boundary at or before ts, given one boundary and the length of a round.
func roundStart(ts, boundary, seconds int64) int64 {
	return ts - (((ts-boundary)%seconds)+seconds)%seconds
}

func addBuyers(ctx context.Context, store db.Store, chainID, from uint64, out *model.FastFeedHistory) error {
	counts, err := store.TicketBuyerTotals(ctx, chainID, from)
	if err != nil {
		return err
	}
	out.Total.Buyers, out.Total.NewBuyers, out.Total.Keys = counts.Buyers, counts.NewBuyers, uint64Ptr(counts.Keys)
	buyers, err := store.TicketBuyers(ctx, chainID, from, topBuyers)
	if err != nil {
		return err
	}
	for _, b := range buyers {
		out.TopBuyers = append(out.TopBuyers, model.TicketBuyer{Address: b.Buyer, Tickets: b.Tickets, Rounds: b.Rounds, Spent: b.Spent.String(), LastRound: b.LastRound})
	}
	return nil
}

// seatCosts prices the finished rounds before the one in progress. Their tickets are the ones that gave
// access up to the end of this round. A window shorter than a round,
// or longer than the sale has run, is left out.
func seatCosts(ctx context.Context, store db.Store, chainID uint64, live *model.FastFeed) ([]model.SeatCost, error) {
	out := []model.SeatCost{}
	for _, window := range seatWindows {
		seconds := uint64(window / time.Second)
		rounds := seconds / live.RoundSeconds
		if rounds == 0 || rounds > live.Round {
			continue
		}
		cost, err := store.SeatCost(ctx, chainID, live.Round-rounds, live.Round)
		if err != nil {
			return nil, err
		}
		out = append(out, model.SeatCost{Seconds: seconds, Rounds: rounds, Priced: cost.Rounds, Cost: cost.Cost.String()})
	}
	return out, nil
}
