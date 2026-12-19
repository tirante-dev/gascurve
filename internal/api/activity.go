package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/model"
)

// activityRange reads one bucket resolution and merges it into steps. Records are a few kB a bucket,
// so no range reads more than about two thousand of them.
type activityRange struct {
	name       string
	duration   time.Duration
	resolution string
	step       time.Duration
	cache      string
}

var activityRanges = map[string]activityRange{
	rangeHour:  {name: rangeHour, duration: time.Hour, resolution: db.Resolution1m, step: time.Minute, cache: cacheHour},
	rangeDay:   {name: rangeDay, duration: 24 * time.Hour, resolution: db.Resolution15m, step: 15 * time.Minute, cache: cacheHistory},
	"7d":       {name: "7d", duration: 7 * 24 * time.Hour, resolution: db.Resolution1h, step: time.Hour, cache: cacheHistory},
	rangeMonth: {name: rangeMonth, duration: 30 * 24 * time.Hour, resolution: db.Resolution1h, step: 6 * time.Hour, cache: cacheHistory},
	"90d":      {name: "90d", duration: 90 * 24 * time.Hour, resolution: db.Resolution1h, step: 24 * time.Hour, cache: cacheHistory},
}

// topContractsInRange is how many leaders by tips a range lists.
const topContractsInRange = 10

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusBadRequest, "bad_request", "range must be one of 1h, 24h, 7d, 30d, 90d")
		return
	}
	var out *model.ActivitySeries
	err := s.store.WithSnapshotTx(r.Context(), func(store db.Store) error {
		var err error
		out, err = buildActivitySeries(r.Context(), store, n.ChainID, rng, s.now())
		return err
	})
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rng.cache, out)
}

// buildActivitySeries merges buckets into steps. A step is known only when every bucket in it is, the
// rule a bucket applies to its blocks; the total merges the known steps alone and says how much that is.
func buildActivitySeries(ctx context.Context, store db.Store, chainID uint64, rng activityRange, now time.Time) (*model.ActivitySeries, error) {
	from, to := now.Add(-rng.duration).Truncate(rng.step), now.Truncate(time.Second).Add(time.Second)
	buckets, err := store.ActivityBuckets(ctx, chainID, rng.resolution, from, to)
	if err != nil {
		return nil, err
	}
	out := &model.ActivitySeries{
		Range: rng.name, Resolution: rng.resolution, Step: int64(rng.step / time.Second), Start: from.Unix(), End: to.Unix(),
		Points: []model.ActivityPoint{}, TopContracts: []model.ContractActivity{},
	}
	var known []db.Activity
	for i := 0; i < len(buckets); {
		t := buckets[i].Start.UTC().Truncate(rng.step)
		point := model.ActivityPoint{T: t.Unix()}
		var parts []db.Activity
		for ; i < len(buckets) && buckets[i].Start.UTC().Truncate(rng.step).Equal(t); i++ {
			if buckets[i].Blocks <= 0 {
				continue
			}
			point.Blocks += buckets[i].Blocks
			parts = append(parts, buckets[i].Activity)
		}
		if point.Blocks == 0 {
			continue
		}
		out.Blocks += point.Blocks
		if merged := db.MergeActivity(parts...); merged.Record != nil {
			point.Activity = model.ActivityWindowOf(merged.Record)
			out.KnownBlocks += point.Blocks
			known = append(known, merged)
		}
		out.Points = append(out.Points, point)
	}
	if len(known) > 0 {
		total := db.MergeActivity(known...)
		out.Total = model.ActivityWindowOf(total.Record)
		out.TopContracts = model.TopContracts(total.Record, topContractsInRange)
	}
	contract, err := fastFeedContract(ctx, store, chainID)
	if err != nil {
		return nil, err
	}
	if contract != nil {
		sales, err := store.TicketBuckets(ctx, chainID, from, to, rng.step)
		if err != nil {
			return nil, err
		}
		feed := &model.TicketSeries{Token: contract.Token, Decimals: contract.Decimals, Points: make([]model.TicketPoint, 0, len(sales))}
		for _, b := range sales {
			feed.Points = append(feed.Points, model.TicketPoint{
				T: b.T.Unix(), Tickets: b.Tickets, Buyers: b.Buyers,
				Revenue: b.Revenue.String(), PriceMin: b.PriceMin.String(), PriceMax: b.PriceMax.String(),
			})
		}
		out.FastFeed = feed
	}
	return out, nil
}

// fastFeedContract is the ticket contract the collector last described, nil on a chain without one
// and until its sales scan has reached the head once: before that the recorded sales are a prefix,
// which would chart as a quiet range. The api reads no RPC, so the collector's checkpoint is the source.
func fastFeedContract(ctx context.Context, store db.Store, chainID uint64) (*model.FastFeed, error) {
	raw, ok, err := store.GetState(ctx, chainID, db.StateLiveActivity)
	if err != nil || !ok {
		return nil, err
	}
	var live model.LiveActivity
	if err := json.Unmarshal([]byte(raw), &live); err != nil {
		return nil, fmt.Errorf("live activity checkpoint: %w", err)
	}
	if live.FastFeed == nil || live.FastFeed.Totals == nil {
		return nil, nil
	}
	return live.FastFeed, nil
}
