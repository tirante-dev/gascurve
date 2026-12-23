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
// so no single read takes more than about maxActivitySteps of them: a longer range reads in parts.
type activityRange struct {
	name       string
	duration   time.Duration
	resolution string
	step       time.Duration
	cache      string
	fixed      *timeWindow // a selected window, nil for a range ending now
}

var activityRanges = map[string]activityRange{
	rangeHour:    {name: rangeHour, duration: time.Hour, resolution: db.Resolution1m, step: time.Minute, cache: cacheHour},
	rangeDay:     {name: rangeDay, duration: 24 * time.Hour, resolution: db.Resolution15m, step: 15 * time.Minute, cache: cacheHistory},
	rangeWeek:    {name: rangeWeek, duration: 7 * 24 * time.Hour, resolution: db.Resolution1h, step: time.Hour, cache: cacheHistory},
	rangeMonth:   {name: rangeMonth, duration: 30 * 24 * time.Hour, resolution: db.Resolution1h, step: 6 * time.Hour, cache: cacheHistory},
	rangeQuarter: {name: rangeQuarter, duration: 90 * 24 * time.Hour, resolution: db.Resolution1h, step: 24 * time.Hour, cache: cacheHistory},
	rangeAll:     {name: rangeAll, duration: 0, resolution: db.Resolution1h, step: 24 * time.Hour, cache: cacheHistory},
}

// maxActivitySteps is the step count past which the all range widens its step to allSpanStep.
const maxActivitySteps = 2000

const allSpanStep = 7 * 24 * time.Hour

// topContractsInRange is how many leaders by tips a range lists.
const topContractsInRange = 10

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	n, ok := s.resolveNetwork(w, r)
	if !ok {
		return
	}
	now := s.now()
	win, err := parseWindow(r, now)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	raw := r.URL.Query().Get("range")
	if raw == "" {
		raw = rangeDay
	}
	rng, ok := activityRanges[raw]
	if win != nil {
		rng, ok = activityWindowRange(*win, now), true
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "range must be one of "+rangeNames)
		return
	}
	var out *model.ActivitySeries
	err = s.store.WithSnapshotTx(r.Context(), func(store db.Store) error {
		var err error
		out, err = buildActivitySeries(r.Context(), store, n.ChainID, rng, now)
		// Minute records are pruned before the quarter hours folded from them, so a window the minutes
		// cannot vouch for is read again from the quarters, and answered with whichever knows more of it.
		if err != nil || win == nil || rng.resolution != db.Resolution1m || out.KnownBlocks == out.Blocks {
			return err
		}
		quarters, err := buildActivitySeries(r.Context(), store, n.ChainID, activityRanges[rangeDay].within(*win, now), now)
		if err == nil && quarters.KnownBlocks*out.Blocks > out.KnownBlocks*quarters.Blocks {
			out = quarters
		}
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
	from, to, step, err := activityWindow(ctx, store, chainID, rng, now)
	if err != nil {
		return nil, err
	}
	out := &model.ActivitySeries{
		Range: rng.name, Resolution: rng.resolution, Step: int64(step / time.Second), Start: from.Unix(), End: to.Unix(),
		Points: []model.ActivityPoint{}, TopContracts: []model.ContractActivity{},
	}
	var known []db.Activity
	span := readSpan(rng.resolution, step)
	for lo := from; lo.Before(to); lo = lo.Add(span) {
		hi := lo.Add(span)
		if hi.After(to) {
			hi = to
		}
		buckets, err := store.ActivityBuckets(ctx, chainID, rng.resolution, lo, hi)
		if err != nil {
			return nil, err
		}
		known = mergeSteps(out, known, buckets, step)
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
		sales, err := store.TicketBuckets(ctx, chainID, from, to, step)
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

// mergeSteps folds buckets, ascending and starting on a step boundary, into out's points and returns
// known with the merged record of each step it could vouch for appended.
func mergeSteps(out *model.ActivitySeries, known []db.Activity, buckets []db.ActivityBucket, step time.Duration) []db.Activity {
	for i := 0; i < len(buckets); {
		t := epochFloor(buckets[i].Start, step)
		point := model.ActivityPoint{T: t.Unix()}
		var parts []db.Activity
		for ; i < len(buckets) && epochFloor(buckets[i].Start, step).Equal(t); i++ {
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
	return known
}

// readSpan is how much of a range one read covers: about maxActivitySteps buckets, in whole steps so
// that no step is split between two reads.
func readSpan(resolution string, step time.Duration) time.Duration {
	steps := max(int64(maxActivitySteps*db.Resolutions[resolution]/step), 1)
	return time.Duration(steps * int64(step))
}

// activityWindow is [from, to) and the step of the window selected, or of a range ending now. The all
// range starts at the step holding the first bucket with blocks, never at 1970, and is empty (from
// equal to to) before there is one; a span too long for its step at maxActivitySteps takes allSpanStep instead.
func activityWindow(ctx context.Context, store db.Store, chainID uint64, rng activityRange, now time.Time) (from, to time.Time, step time.Duration, err error) {
	if rng.fixed != nil {
		return rng.fixed.from, rng.fixed.to, rng.step, nil
	}
	to, step = now.Truncate(time.Second).Add(time.Second), rng.step
	if rng.duration > 0 {
		return epochFloor(now.Add(-rng.duration), step), to, step, nil
	}
	first, ok, err := store.FirstBucket(ctx, chainID, rng.resolution)
	// A first bucket at or past the end is a clock behind the collector's: an empty window, never an inverted one.
	if err != nil || !ok || !first.Before(to) {
		return to, to, step, err
	}
	if to.Sub(epochFloor(first, step)) > maxActivitySteps*step {
		step = allSpanStep
	}
	return epochFloor(first, step), to, step, nil
}

// epochFloor aligns t down to step from the unix epoch, as TicketBuckets aligns its steps. Truncate
// aligns from year 1 instead, which agrees only for steps dividing a day: a week would split the two.
func epochFloor(t time.Time, step time.Duration) time.Time {
	secs := int64(step / time.Second)
	unix := t.Unix()
	return time.Unix(unix-((unix%secs)+secs)%secs, 0).UTC()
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
