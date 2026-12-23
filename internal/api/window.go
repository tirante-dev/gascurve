package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
)

// rangeCustom names a window asked for by its own bounds rather than by one of the ranges.
const rangeCustom = "custom"

// windowSettles is how long after a window closes its rows can still change: the collector's gap
// filler and its last bucket land behind the head. A window older than that is cached as history.
const windowSettles = 5 * time.Minute

// The widest custom window each series resolution serves. A narrower one reads the finer rows.
const (
	maxBlockWindow   = time.Hour
	maxMinuteWindow  = 36 * time.Hour
	maxQuarterWindow = 30 * 24 * time.Hour
)

var errWindow = errors.New("from and to must be unix seconds, from before to and from not in the future")

// activityWindows are the steps a custom activity window takes, narrowest first, by the widest span
// each serves.
var activityWindows = []struct {
	span time.Duration
	rng  activityRange
}{
	{2 * time.Hour, activityRange{resolution: db.Resolution1m, step: time.Minute}},
	{12 * time.Hour, activityRange{resolution: db.Resolution1m, step: 5 * time.Minute}},
	{48 * time.Hour, activityRange{resolution: db.Resolution15m, step: 15 * time.Minute}},
	{14 * 24 * time.Hour, activityRange{resolution: db.Resolution1h, step: time.Hour}},
	{60 * 24 * time.Hour, activityRange{resolution: db.Resolution1h, step: 6 * time.Hour}},
}

// timeWindow is a half-open [from, to) a client selected.
type timeWindow struct {
	from, to time.Time
}

// parseWindow reads from and to, nil when neither is given. The end is held to the serving clock, so
// a client whose clock runs ahead still gets the window up to now.
func parseWindow(r *http.Request, now time.Time) (*timeWindow, error) {
	q := r.URL.Query()
	if !q.Has("from") && !q.Has("to") {
		return nil, nil
	}
	from, errFrom := strconv.ParseInt(q.Get("from"), 10, 64)
	to, errTo := strconv.ParseInt(q.Get("to"), 10, 64)
	to = min(to, now.Unix()+1)
	if errFrom != nil || errTo != nil || from < 0 || from >= to {
		return nil, errWindow
	}
	return &timeWindow{from: time.Unix(from, 0).UTC(), to: time.Unix(to, 0).UTC()}, nil
}

// widen aligns the window outwards to whole steps, so no bucket it touches is left out or cut, and
// holds the end to the serving clock again.
func (w timeWindow) widen(step time.Duration, now time.Time) timeWindow {
	to := epochFloor(w.to, step)
	if to.Before(w.to) {
		to = to.Add(step)
	}
	if end := time.Unix(now.Unix()+1, 0).UTC(); to.After(end) {
		to = end
	}
	return timeWindow{from: epochFloor(w.from, step), to: to}
}

func (w timeWindow) cache(now time.Time) string {
	if now.Sub(w.to) < windowSettles {
		return cacheHour
	}
	return cacheHistory
}

// requestRange is the range a series endpoint was asked for: a named one, or the window from and to
// select, which wins over a name sent beside it. It answers the request itself when it returns false.
func (s *Server) requestRange(w http.ResponseWriter, r *http.Request, chainID uint64) (seriesRange, bool) {
	now := s.now()
	win, err := parseWindow(r, now)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return seriesRange{}, false
	}
	if win == nil {
		rng, ok := parseRange(r.URL.Query().Get("range"))
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "range must be one of "+rangeNames)
		}
		return rng, ok
	}
	rng, err := windowRange(r.Context(), s.store, chainID, *win, now)
	if err != nil {
		s.internal(w, err)
		return seriesRange{}, false
	}
	return rng, true
}

// windowRange picks the finest resolution a window can be served at. Block rows are pruned long before
// the buckets folded from them, so a window reaching past the oldest one reads minutes instead.
func windowRange(ctx context.Context, store db.Store, chainID uint64, win timeWindow, now time.Time) (seriesRange, error) {
	span := win.to.Sub(win.from)
	name := rangeQuarter
	switch {
	case span <= maxBlockWindow:
		oldest, err := store.OldestBlock(ctx, chainID)
		if err != nil {
			return seriesRange{}, err
		}
		name = rangeDay
		if oldest != nil && !oldest.TS.After(win.from) {
			name = rangeHour
		}
	case span <= maxMinuteWindow:
		name = rangeDay
	case span <= maxQuarterWindow:
		name = rangeMonth
	}
	rng := ranges[name]
	rng.name, rng.cache = rangeCustom, win.cache(now)
	if rng.resolution != "" {
		win = win.widen(db.Resolutions[rng.resolution], now)
	}
	rng.fixed = &win
	return rng, nil
}

func activityWindowRange(win timeWindow, now time.Time) activityRange {
	rng := activityRanges[rangeQuarter]
	for _, w := range activityWindows {
		if win.to.Sub(win.from) <= w.span {
			rng = w.rng
			break
		}
	}
	return rng.within(win, now)
}

func (r activityRange) within(win timeWindow, now time.Time) activityRange {
	fixed := win.widen(r.step, now)
	r.name, r.duration, r.cache, r.fixed = rangeCustom, 0, win.cache(now), &fixed
	return r
}
