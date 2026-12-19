// The activity backfill fills in buckets whose block rows are gone: everything stored before activity
// existed, which neither the receipt repair (rows only) nor history_epoch (backfill buckets only)
// reaches. See docs/ARCHITECTURE.md.

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/nitro"
)

// activityCursor is the durable progress: the hours in [Floor, Below) are still to be examined, newest
// first. Top is the prune frontier the pass started from, cut to its hour so no hour straddles two
// passes; a frontier past it opens a new pass over [Top, frontier) alone, so hours left unknown on
// purpose are not read again.
type activityCursor struct {
	Top   time.Time `json:"top"`
	Below time.Time `json:"below"`
	Floor time.Time `json:"floor"`
	Done  bool      `json:"done"`
}

// activityHour accumulates the blocks of one hour, read downwards from the highest block its hourly
// bucket counted, until a block of the hour before shows up.
type activityHour struct {
	gen      uint64
	frontier time.Time
	start    time.Time
	want     int64
	top      uint64
	next     uint64
	parent   string
	read     int64
	// minutes holds a record per minute; unknown marks a minute with a block whose receipts lacked
	// a field, which leaves that minute and everything wider over it unknown.
	minutes map[time.Time]*activity.Record
	counts  map[time.Time]int64
	unknown map[time.Time]bool
	// Blocks above narrowTo (never 0, the walk stops at 1) are read one at a time after a batch
	// failed, so a bad block costs the hour only itself. failures counts a lone block's attempts and restarts the unlinked rereads;
	// neither is reset by a later batch succeeding.
	narrowTo uint64
	failures int
	restarts int
}

func (f *Follower) loadActivityCursor(ctx context.Context) (*activityCursor, error) {
	raw, ok, err := f.store.GetState(ctx, f.chainID, db.StateActivityBackfill)
	if err != nil || !ok {
		return &activityCursor{}, err
	}
	c := &activityCursor{}
	if err := json.Unmarshal([]byte(raw), c); err != nil {
		f.log.Warn("unreadable activity backfill cursor, starting the pass again", "value", raw, "err", err.Error())
		return &activityCursor{}, nil
	}
	return c, nil
}

// saveActivityCursorAt refuses a cursor decided before a rewind or rebuild.
func (f *Follower) saveActivityCursorAt(ctx context.Context, gen uint64, c *activityCursor) error {
	return f.withGeneration(ctx, gen, func(s db.Store) error { return f.saveActivityCursor(ctx, s, c) })
}

func (f *Follower) saveActivityCursor(ctx context.Context, s db.Store, c *activityCursor) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetState(ctx, f.chainID, db.StateActivityBackfill, string(b))
}

// activityMinutesFrom is where prune stops clearing minute activity: a minute before it is not filled.
func (f *Follower) activityMinutesFrom(frontier time.Time) time.Time {
	minutes := f.now().Add(-f.cfg.SampleRetention)
	if frontier.Before(minutes) {
		return frontier
	}
	return minutes
}

// activityMustWait is the deferral policy on the activity backfill's own count.
func (f *Follower) activityMustWait() bool { return f.deferredWait(&f.activityDeferrals) }

// ActivityStep reads one batch of the hour in progress, or picks the next hour. A step discarded by a
// rewind drops the hour, which is read again from its top.
func (f *Follower) ActivityStep(ctx context.Context) (BackfillStatus, error) {
	status, err := f.activityStep(ctx)
	if errors.Is(err, errStaleGeneration) {
		f.activityHour = nil
		f.log.Warn("activity backfill step discarded after a rewind", "err", err.Error())
		return BackfillIdle, nil
	}
	return status, err
}

func (f *Follower) activityStep(ctx context.Context) (BackfillStatus, error) {
	if err := f.ensureInit(ctx); err != nil {
		return BackfillIdle, err
	}
	gen, err := f.generation(ctx, f.store)
	if err != nil {
		return BackfillIdle, err
	}
	frontier, err := f.pruneFrontier(ctx)
	if err != nil {
		return BackfillIdle, err
	}
	if frontier.IsZero() {
		// Nothing has been pruned, so every bucket still has its rows and the receipt repair's.
		return BackfillDone, nil
	}
	c, err := f.loadActivityCursor(ctx)
	if err != nil {
		return BackfillIdle, err
	}
	top := frontier.UTC().Truncate(time.Hour)
	if c.Top.IsZero() || (c.Done && top.After(c.Top)) {
		c.Floor, c.Top, c.Below, c.Done = c.Top, top, top, false
		if err := f.saveActivityCursorAt(ctx, gen, c); err != nil {
			return BackfillIdle, err
		}
	}
	if c.Done {
		return BackfillDone, nil
	}
	h := f.activityHour
	if h == nil || h.gen != gen {
		return f.startActivityHour(ctx, c, frontier, gen)
	}
	if f.activityMustWait() {
		return BackfillIdle, nil
	}
	return f.readActivityBatch(ctx, c, h)
}

// startActivityHour picks the newest hour left with a bucket that has blocks but no activity.
func (f *Follower) startActivityHour(ctx context.Context, c *activityCursor, frontier time.Time, gen uint64) (BackfillStatus, error) {
	f.activityHour = nil
	start, ok, err := f.store.NewestActivityGap(ctx, f.chainID, c.Floor, c.Below, f.activityMinutesFrom(frontier))
	if err != nil {
		return BackfillIdle, err
	}
	if !ok {
		c.Done = true
		f.log.Info("activity backfill finished", "from", c.Floor, "to", c.Top)
		return BackfillDone, f.saveActivityCursorAt(ctx, gen, c)
	}
	hour := start.UTC().Truncate(time.Hour)
	hourly, err := f.store.Buckets(ctx, f.chainID, db.Resolution1h, hour, hour.Add(time.Hour))
	if err != nil {
		return BackfillIdle, err
	}
	if len(hourly) == 0 || hourly[0].Blocks <= 0 {
		f.log.Info("passing over an hour with no hourly bucket to read blocks from", "hour", hour)
		return f.closeActivityHour(ctx, c, hour, gen)
	}
	f.activityHour = &activityHour{gen: gen, frontier: frontier, start: hour, want: hourly[0].Blocks, top: hourly[0].LastBlock + 1}
	f.activityHour.restart()
	return BackfillProgressed, nil
}

// restart forgets what was read of the hour, keeping the failure counts.
func (h *activityHour) restart() {
	h.next, h.parent, h.read = h.top, "", 0
	h.minutes, h.counts, h.unknown = map[time.Time]*activity.Record{}, map[time.Time]int64{}, map[time.Time]bool{}
}

// errActivityUnlinked is a batch that does not build on the one above it. Either could be the stale
// one, so the hour is read again from its top rather than the lower batch alone.
var errActivityUnlinked = errors.New("not the parent of the block read above it")

// readActivityBatch reads the batch below the lowest block read so far. Starting at the highest block
// the hourly bucket counted means a tail the bucket never got is not counted here either.
func (f *Follower) readActivityBatch(ctx context.Context, c *activityCursor, h *activityHour) (BackfillStatus, error) {
	n := uint64(f.cfg.HeaderBatchSize)
	if avail := uint64(max(f.rpc.Available(), 0)) / 2; avail < n {
		n = max(avail, minBackfillBatch)
	}
	// Once the hour's count is in, one block is enough to show the hour is over, and the fewer blocks
	// of the hour below are read, the fewer can fail this one.
	if (h.narrowTo > 0 && h.next > h.narrowTo) || h.read >= h.want {
		n = 1
	}
	// Block 0 is never stored, so the walk ends at block 1 as the backfill's does.
	n = min(n, h.next-1)
	if n == 0 {
		return f.finishActivityHour(ctx, c, h)
	}
	from := h.next - n
	numbers := make([]uint64, 0, n)
	for i := from; i < h.next; i++ {
		numbers = append(numbers, i)
	}
	headers, err := f.rpc.HeadersByNumbers(ctx, numbers)
	if err == nil {
		err = checkActivityBatch(headers, numbers, h.parent)
	}
	if err != nil {
		return f.activityFailed(ctx, c, h, from, fmt.Errorf("activity headers %d..%d: %w", from, h.next-1, err))
	}
	h.failures = 0
	end := h.start.Add(time.Hour)
	for i := len(headers) - 1; i >= 0; i-- {
		hd := headers[i]
		ts := time.Unix(int64(hd.Timestamp), 0).UTC()
		if ts.Before(h.start) {
			return f.finishActivityHour(ctx, c, h)
		}
		if !ts.Before(end) {
			f.log.Warn("passing over an hour whose hourly bucket ends past it", "hour", h.start, "block", hd.Number)
			return f.closeActivityHour(ctx, c, h.start, h.gen)
		}
		m := ts.Truncate(time.Minute)
		h.counts[m]++
		h.read++
		if hd.Activity == nil {
			h.unknown[m] = true
			continue
		}
		rec := h.minutes[m]
		if rec == nil {
			rec = activity.New()
			h.minutes[m] = rec
		}
		rec.Merge(hd.Activity)
	}
	h.next, h.parent = from, headers[0].ParentHash
	if h.next <= 1 {
		return f.finishActivityHour(ctx, c, h)
	}
	return BackfillProgressed, nil
}

func checkActivityBatch(headers []nitro.Header, numbers []uint64, childParent string) error {
	if len(headers) != len(numbers) {
		return fmt.Errorf("got %d of %d", len(headers), len(numbers))
	}
	if headers[0].Number != numbers[0] {
		return fmt.Errorf("start at %d, asked for %d", headers[0].Number, numbers[0])
	}
	if err := verifyChain(headers); err != nil {
		return err
	}
	if hashMismatch(headers[len(headers)-1].Hash, childParent) {
		return fmt.Errorf("block %d: %w", headers[len(headers)-1].Number, errActivityUnlinked)
	}
	return nil
}

// activityFailed leaves the hour unknown only for what the hour itself does: an endpoint that is down
// or throttling is waited out, since the cursor never comes back to an hour it passed. A failed batch
// is narrowed to single blocks, and a lone block, or a reread from the top, gets maxRepairAttempts.
func (f *Follower) activityFailed(ctx context.Context, c *activityCursor, h *activityHour, from uint64, cause error) (BackfillStatus, error) {
	if nitro.IsEndpointError(cause) || errors.Is(cause, nitro.ErrRateLimited) {
		return BackfillIdle, cause
	}
	switch {
	case errors.Is(cause, errActivityUnlinked):
		h.restarts++
		h.restart()
		if h.restarts < maxRepairAttempts {
			return BackfillIdle, cause
		}
	case h.next-from > 1:
		h.narrowTo = from
		return BackfillIdle, cause
	default:
		h.failures++
		if h.failures < maxRepairAttempts {
			return BackfillIdle, cause
		}
	}
	f.log.Warn("passing over an hour after repeated failures, its activity stays unknown", "hour", h.start, "err", cause.Error())
	return f.closeActivityHour(ctx, c, h.start, h.gen)
}

// closeActivityHour moves the cursor below an hour without writing anything for it.
func (f *Follower) closeActivityHour(ctx context.Context, c *activityCursor, hour time.Time, gen uint64) (BackfillStatus, error) {
	f.activityHour = nil
	c.Below = hour
	return BackfillProgressed, f.saveActivityCursorAt(ctx, gen, c)
}

// finishActivityHour merges the hour the way RebuildBuckets does (a minute from its blocks, a wider
// bucket from the buckets a resolution finer) and writes every record whose bucket counted exactly
// the blocks it was merged from.
func (f *Follower) finishActivityHour(ctx context.Context, c *activityCursor, h *activityHour) (BackfillStatus, error) {
	minutesFrom := f.activityMinutesFrom(h.frontier)
	parts := map[time.Time]db.ActivityFill{}
	for m, blocks := range h.counts {
		fill := db.ActivityFill{Start: m, Blocks: blocks}
		if !h.unknown[m] {
			fill.Activity = db.MergeActivity(db.Activity{Record: h.minutes[m]})
		}
		parts[m] = fill
	}
	fills := map[string][]db.ActivityFill{}
	var read int64
	for _, res := range db.ResolutionOrder {
		width := db.Resolutions[res]
		wider := map[time.Time][]db.ActivityFill{}
		for start, p := range parts {
			wider[start.Truncate(width)] = append(wider[start.Truncate(width)], p)
		}
		next := map[time.Time]db.ActivityFill{}
		for start, group := range wider {
			fill := db.ActivityFill{Start: start}
			acts := make([]db.Activity, len(group))
			for i, p := range group {
				fill.Blocks += p.Blocks
				acts[i] = p.Activity
			}
			fill.Activity = db.MergeActivity(acts...)
			next[start] = fill
			if res == db.Resolution1m && start.Before(minutesFrom) {
				continue
			}
			fills[res] = append(fills[res], fill)
			if res == db.Resolution1h {
				read = fill.Blocks
			}
		}
		parts = next
	}
	if read != h.want {
		f.log.Info("an hour holds blocks its hourly bucket did not count, leaving the hour's own activity unknown",
			"hour", h.start, "read", read, "counted", h.want)
	}
	f.activityHour = nil
	c.Below = h.start
	if err := f.withGeneration(ctx, h.gen, func(s db.Store) error {
		for _, res := range db.ResolutionOrder {
			if err := s.FillActivity(ctx, f.chainID, res, fills[res]); err != nil {
				return err
			}
		}
		return f.saveActivityCursor(ctx, s, c)
	}); err != nil {
		return BackfillIdle, err
	}
	f.log.Info("filled an hour's activity from receipts", "hour", h.start, "blocks", read)
	return BackfillProgressed, nil
}
