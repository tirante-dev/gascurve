package collector

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/db/dbtest"
	"github.com/tirante-dev/gascurve/internal/nitro"
)

// Blocks are 30 s apart in these tests, so an hour holds 120 blocks and a minute two: hour 07:00 is
// blocks 0..119, 08:00 is 120..239 and 09:00 is 240..359.
const activitySpacing = 30

func activityRPC() *fakeRPC {
	rpc := newFakeRPC(1000)
	rpc.spacing = activitySpacing
	rpc.activity = func(n uint64) *activity.Record {
		r := activity.New()
		r.Txs = 1
		r.FeeWei = new(big.Int).SetUint64(n)
		return r
	}
	return rpc
}

func blockTime(n uint64) time.Time {
	return baseTime.Add(time.Duration(n*activitySpacing) * time.Second)
}

// seedPrunedBuckets folds [from, to] into buckets with no activity and no rows behind them, the way
// history stored before activity existed looks once its rows are pruned.
func seedPrunedBuckets(t *testing.T, rpc *fakeRPC, store *dbtest.MemStore, from, to uint64, skip ...uint64) {
	t.Helper()
	skipped := map[uint64]bool{}
	for _, n := range skip {
		skipped[n] = true
	}
	var rows []db.Block
	for n := from; n <= to; n++ {
		if skipped[n] {
			continue
		}
		rows = append(rows, db.Block{
			ChainID: 4663, Number: n, Hash: rpc.hashFor(n), ParentHash: rpc.hashFor(n - 1), TS: blockTime(n),
			GasUsed: gasFor(n), BaseFee: db.NewWei(feeFor(n)), TxCount: 1, PricingVersion: db.PricingFull,
		})
	}
	if err := store.FoldBuckets(context.Background(), db.FoldBlocks(rows, func(uint64) sql.NullInt64 { return sql.NullInt64{} })); err != nil {
		t.Fatal(err)
	}
}

func activityFollower(t *testing.T, rpc *fakeRPC, store *dbtest.MemStore, frontier time.Time, opts ...func(*Options)) *Follower {
	t.Helper()
	f := newTestFollower(t, rpc, store, opts...)
	if err := store.SetState(context.Background(), 4663, db.StatePruneFrontier, frontier.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	return f
}

func runActivity(t *testing.T, f *Follower) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		status, err := f.ActivityStep(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if status == BackfillDone {
			return
		}
	}
	t.Fatal("the activity backfill did not finish")
}

func bucketActivity(t *testing.T, store *dbtest.MemStore, res string, start time.Time) *activity.Record {
	t.Helper()
	got, err := store.ActivityBuckets(context.Background(), 4663, res, start, start.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("%s bucket at %v: got %d rows", res, start, len(got))
	}
	return got[0].Activity.Record
}

func storedActivityCursor(t *testing.T, f *Follower) *activityCursor {
	t.Helper()
	c, err := f.loadActivityCursor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestActivityBackfillFillsPrunedHoursAtEveryResolution(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 359)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	runActivity(t, f)

	for _, tc := range []struct {
		res   string
		start time.Time
		txs   uint64
		fee   uint64
	}{
		{db.Resolution1h, baseTime.Add(time.Hour), 120, (120 + 239) * 120 / 2},
		{db.Resolution1h, baseTime.Add(2 * time.Hour), 120, (240 + 359) * 120 / 2},
		{db.Resolution15m, baseTime.Add(time.Hour + 15*time.Minute), 30, (150 + 179) * 30 / 2},
		{db.Resolution1m, baseTime.Add(2*time.Hour + 59*time.Minute), 2, 358 + 359},
	} {
		r := bucketActivity(t, store, tc.res, tc.start)
		if r == nil || r.Txs != tc.txs || r.FeeWei.Uint64() != tc.fee {
			t.Errorf("%s at %v: got %+v, want %d txs and %d wei", tc.res, tc.start, r, tc.txs, tc.fee)
		}
	}
	c := storedActivityCursor(t, f)
	if !c.Done || !c.Below.Equal(baseTime.Add(time.Hour)) {
		t.Fatalf("cursor %+v", c)
	}
}

func TestActivityBackfillReadsEachHourOnceFromItsLastBlock(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 359)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	runActivity(t, f)
	// Newest hour first, from its last block down, one block past each hour's start.
	if first := rpc.headerCalls[0]; first[0] != 350 || first[len(first)-1] != 359 {
		t.Fatalf("first batch %v", first)
	}
	// Every block once, and the one that shows an hour is over once more for the hour below.
	seen := map[uint64]int{}
	for _, call := range rpc.headerCalls {
		for _, n := range call {
			seen[n]++
		}
	}
	for n := uint64(120); n <= 359; n++ {
		want := 1
		if n == 239 {
			want = 2
		}
		if seen[n] != want {
			t.Fatalf("block %d read %d times, want %d", n, seen[n], want)
		}
	}
	if f.activityHour != nil {
		t.Fatal("an hour is still in progress after the pass finished")
	}
}

func TestActivityBackfillLeavesBucketsThatCountedOtherBlocksUnknown(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	// Hour 07:00 was stored from block 100 on and hour 08:00 lacks block 200 (minute 08:40).
	seedPrunedBuckets(t, rpc, store, 100, 239, 200)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	runActivity(t, f)

	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)); r != nil {
		t.Fatalf("an hour short of a block was filled: %+v", r)
	}
	if r := bucketActivity(t, store, db.Resolution15m, baseTime.Add(time.Hour+30*time.Minute)); r != nil {
		t.Fatal("the quarter short of a block was filled")
	}
	if r := bucketActivity(t, store, db.Resolution1m, baseTime.Add(time.Hour+40*time.Minute)); r != nil {
		t.Fatal("the minute short of a block was filled")
	}
	if r := bucketActivity(t, store, db.Resolution15m, baseTime.Add(time.Hour+45*time.Minute)); r == nil || r.Txs != 30 {
		t.Fatalf("a whole quarter of the same hour: %+v", r)
	}
	// The partial first hour: only the minutes it stored whole get a record.
	if r := bucketActivity(t, store, db.Resolution1h, baseTime); r != nil {
		t.Fatal("the partial first hour was filled")
	}
	if r := bucketActivity(t, store, db.Resolution1m, baseTime.Add(50*time.Minute)); r == nil || r.Txs != 2 {
		t.Fatalf("a whole minute of the partial hour: %+v", r)
	}
}

func TestActivityBackfillLeavesAMinuteWithUnreadableReceiptsUnknown(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	base := rpc.activity
	rpc.activity = func(n uint64) *activity.Record {
		if n == 130 {
			return nil
		}
		return base(n)
	}
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	runActivity(t, f)
	if bucketActivity(t, store, db.Resolution1m, baseTime.Add(time.Hour+5*time.Minute)) != nil ||
		bucketActivity(t, store, db.Resolution15m, baseTime.Add(time.Hour)) != nil ||
		bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)) != nil {
		t.Fatal("a window over a block without a record was filled")
	}
	if r := bucketActivity(t, store, db.Resolution1m, baseTime.Add(time.Hour+6*time.Minute)); r == nil {
		t.Fatal("the next minute was left unknown")
	}
}

func TestActivityBackfillKeepsActivityAlreadyStored(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	kept := activity.New()
	kept.Txs = 999
	for k, b := range store.BucketRows {
		b.Activity = db.Activity{Record: kept}
		store.BucketRows[k] = b
	}
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	runActivity(t, f)
	if len(rpc.headerCalls) != 0 {
		t.Fatalf("read %d batches for hours with nothing missing", len(rpc.headerCalls))
	}
	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)); r.Txs != 999 {
		t.Fatal("stored activity was replaced")
	}
}

func TestActivityBackfillSkipsMinutesPruneWouldClear(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	f.now = func() time.Time { return baseTime.Add(10 * time.Hour) }
	f.cfg.SampleRetention = 8*time.Hour + 30*time.Minute
	runActivity(t, f)
	if bucketActivity(t, store, db.Resolution1m, baseTime.Add(time.Hour)) != nil {
		t.Fatal("a minute older than sample_retention was filled")
	}
	if bucketActivity(t, store, db.Resolution1m, baseTime.Add(time.Hour+45*time.Minute)) == nil {
		t.Fatal("a minute inside sample_retention was not filled")
	}
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)) == nil {
		t.Fatal("the hour was not filled")
	}
}

func TestActivityBackfillNeedsAPruneFrontier(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := newTestFollower(t, rpc, store)
	if status, err := f.ActivityStep(context.Background()); err != nil || status != BackfillDone {
		t.Fatalf("status %v, err %v", status, err)
	}
	if len(rpc.headerCalls) != 0 {
		t.Fatal("read blocks with nothing pruned")
	}
}

func TestActivityBackfillOnlyExaminesWhatPruneAddedSinceItFinished(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	// Hour 08:00 counted a block it does not hold, so the pass leaves its hourly bucket unknown.
	seedPrunedBuckets(t, rpc, store, 120, 239, 200)
	f := activityFollower(t, rpc, store, baseTime.Add(2*time.Hour))
	runActivity(t, f)
	reads := len(rpc.headerCalls)

	seedPrunedBuckets(t, rpc, store, 240, 359)
	if err := store.SetState(context.Background(), 4663, db.StatePruneFrontier, baseTime.Add(3*time.Hour).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	runActivity(t, f)
	for _, call := range rpc.headerCalls[reads:] {
		if call[0] < 230 {
			t.Fatalf("read hour 08:00 again: %v", call)
		}
	}
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(2*time.Hour)) == nil {
		t.Fatal("the newly pruned hour was not filled")
	}
	c := storedActivityCursor(t, f)
	if !c.Floor.Equal(baseTime.Add(2*time.Hour)) || !c.Top.Equal(baseTime.Add(3*time.Hour)) {
		t.Fatalf("cursor %+v", c)
	}
}

func TestActivityBackfillPassesOverAnHourAfterRepeatedFailures(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 359)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	ctx := context.Background()
	if _, err := f.ActivityStep(ctx); err != nil {
		t.Fatal(err)
	}
	rpc.errs["HeadersByNumbers"] = errRPC
	// The failed batch narrows to one block, which then gets its attempts.
	for i := 0; i < maxRepairAttempts; i++ {
		if _, err := f.ActivityStep(ctx); !errors.Is(err, errRPC) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if status, err := f.ActivityStep(ctx); err != nil || status != BackfillProgressed {
		t.Fatalf("status %v, err %v", status, err)
	}
	delete(rpc.errs, "HeadersByNumbers")
	runActivity(t, f)
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(2*time.Hour)) != nil {
		t.Fatal("the hour that failed was filled")
	}
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)) == nil {
		t.Fatal("the hour below it was not filled")
	}
}

func TestActivityBackfillRetriesABatchThatDoesNotLink(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	ctx := context.Background()
	rpc.parentOverride = map[uint64]string{230: "0xother"}
	for i := 0; i < 2; i++ {
		if _, err := f.ActivityStep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.ActivityStep(ctx); !errors.Is(err, errActivityUnlinked) {
		t.Fatalf("a batch that does not link: %v", err)
	}
	rpc.parentOverride = nil
	runActivity(t, f)
	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)); r == nil || r.Txs != 120 {
		t.Fatalf("hour after a retried batch: %+v", r)
	}
}

func TestActivityBackfillStartsTheHourAgainAfterARewind(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := f.ActivityStep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetState(ctx, 4663, db.StateGeneration, "9"); err != nil {
		t.Fatal(err)
	}
	runActivity(t, f)
	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)); r == nil || r.Txs != 120 {
		t.Fatalf("hour after a rewind: %+v", r)
	}
}

func TestActivityBackfillDropsAStepARewindOvertakes(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	ctx := context.Background()
	rpc.hooks["HeadersByNumbers"] = func() {
		if n := rpc.calledTimes("HeadersByNumbers"); n == 12 {
			if err := store.SetState(ctx, 4663, db.StateGeneration, "9"); err != nil {
				t.Error(err)
			}
		}
	}
	runActivity(t, f)
	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)); r == nil || r.Txs != 120 {
		t.Fatalf("hour after a discarded step: %+v", r)
	}
}

func TestActivityBackfillRestartsOnAnUnreadableCursor(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	if err := store.SetState(context.Background(), 4663, db.StateActivityBackfill, "{"); err != nil {
		t.Fatal(err)
	}
	runActivity(t, f)
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)) == nil {
		t.Fatal("the pass did not run")
	}
}

func TestActivityBackfillPassesOverAnHourWithNoHourlyBucket(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	for k, b := range store.BucketRows {
		if b.Resolution == db.Resolution1h {
			delete(store.BucketRows, k)
		}
	}
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	runActivity(t, f)
	if len(rpc.headerCalls) != 0 {
		t.Fatal("read blocks without an hourly bucket to bound them")
	}
}

func TestActivityBackfillYieldsToABusyFastLoop(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	ctx := context.Background()
	if _, err := f.ActivityStep(ctx); err != nil {
		t.Fatal(err)
	}
	f.behind.Store(1_000)
	if status, err := f.ActivityStep(ctx); err != nil || status != BackfillIdle {
		t.Fatalf("status %v, err %v", status, err)
	}
	if len(rpc.headerCalls) != 0 {
		t.Fatal("read blocks while the fast loop was behind")
	}
}

func TestActivityBackfillReportsStoreErrors(t *testing.T) {
	for _, method := range []string{"NewestActivityGap", "Buckets", "FillActivity", "GetState"} {
		t.Run(method, func(t *testing.T) {
			rpc, store := activityRPC(), dbtest.New()
			seedPrunedBuckets(t, rpc, store, 120, 239)
			f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
			if err := f.ensureInit(context.Background()); err != nil {
				t.Fatal(err)
			}
			store.FailOn[method] = true
			var err error
			for i := 0; i < 100 && err == nil; i++ {
				_, err = f.ActivityStep(context.Background())
			}
			if err == nil {
				t.Fatal("no error reached the caller")
			}
		})
	}
}

// TestRunHistoryFillsActivityOnceTheBackfillIsDone: the history loop reaches the activity backfill
// only behind a finished backfill, and an error in it backs off rather than ending the loop.
func TestRunHistoryFillsActivityOnceTheBackfillIsDone(t *testing.T) {
	ctx := context.Background()
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour), func(o *Options) { o.Sleep = quickSleep })
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.runHistory(hctx)
	}()
	time.Sleep(50 * time.Millisecond)
	if n := rpc.calledTimes("HeadersByNumbers"); n != 0 {
		t.Fatalf("read %d batches before the backfill finished", n)
	}
	store.SetFailure("NewestActivityGap", true)
	if err := f.saveCursor(ctx, store, &backfillCursor{Done: true}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	store.SetFailure("NewestActivityGap", false)
	waitFor(t, "the hour's activity", func() bool {
		got, err := store.ActivityBuckets(ctx, 4663, db.Resolution1h, baseTime.Add(time.Hour), baseTime.Add(2*time.Hour))
		return err == nil && len(got) == 1 && got[0].Activity.Record != nil
	})
	cancel()
	<-done
}

func TestActivityBackfillPassesOverAnHourThatNeverLinks(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	rpc.parentOverride = map[uint64]string{230: "0xother"}
	unlinked := 0
	for i := 0; i < 100; i++ {
		status, err := f.ActivityStep(context.Background())
		if errors.Is(err, errActivityUnlinked) {
			unlinked++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if status == BackfillDone {
			break
		}
	}
	// The last reread passes over the hour rather than failing.
	if unlinked != maxRepairAttempts-1 {
		t.Fatalf("%d unlinked rereads, want %d", unlinked, maxRepairAttempts-1)
	}
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)) != nil {
		t.Fatal("an hour that never linked was filled")
	}
}

func TestActivityBackfillWaitsOutAnEndpoint(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 239)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	ctx := context.Background()
	if _, err := f.ActivityStep(ctx); err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{&nitro.EndpointError{Err: errRPC}, fmt.Errorf("batch: %w", nitro.ErrRateLimited)} {
		rpc.errs["HeadersByNumbers"] = cause
		for i := 0; i < 3*maxRepairAttempts; i++ {
			if status, err := f.ActivityStep(ctx); err == nil || status != BackfillIdle {
				t.Fatalf("%v: status %v, err %v", cause, status, err)
			}
		}
	}
	delete(rpc.errs, "HeadersByNumbers")
	runActivity(t, f)
	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)); r == nil || r.Txs != 120 {
		t.Fatalf("hour after an outage: %+v", r)
	}
}

func TestActivityBackfillLosesOnlyTheHourOfABadBlock(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 1, 359)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	rpc.badHeaders = map[uint64]bool{180: true}
	for i := 0; i < 1000; i++ {
		status, err := f.ActivityStep(context.Background())
		if err != nil && !errors.Is(err, errRPC) {
			t.Fatal(err)
		}
		if status == BackfillDone {
			break
		}
	}
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(time.Hour)) != nil {
		t.Fatal("the hour holding the bad block was filled")
	}
	for hour, txs := range map[time.Duration]uint64{0: 119, 2 * time.Hour: 120} {
		if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(hour)); r == nil || r.Txs != txs {
			t.Fatalf("hour %v beside the bad block: %+v", hour, r)
		}
	}
	// The minutes above the bad block were read before it, one block at a time from the batch that failed.
	if r := bucketActivity(t, store, db.Resolution1m, blockTime(200)); r != nil {
		t.Fatal("a minute of an hour left unknown was filled")
	}
}

func TestActivityBackfillNeverReadsBlockZero(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 1, 119)
	f := activityFollower(t, rpc, store, baseTime.Add(3*time.Hour))
	rpc.badHeaders = map[uint64]bool{0: true}
	runActivity(t, f)
	if r := bucketActivity(t, store, db.Resolution1h, baseTime); r == nil || r.Txs != 119 {
		t.Fatalf("the first hour: %+v", r)
	}
}

func TestActivityBackfillPassesOnlyWholeHours(t *testing.T) {
	rpc, store := activityRPC(), dbtest.New()
	seedPrunedBuckets(t, rpc, store, 120, 359)
	f := activityFollower(t, rpc, store, baseTime.Add(2*time.Hour+30*time.Minute))
	runActivity(t, f)
	if bucketActivity(t, store, db.Resolution1h, baseTime.Add(2*time.Hour)) != nil {
		t.Fatal("the hour the frontier is inside was filled")
	}
	calls := len(rpc.headerCalls)
	for _, m := range []time.Duration{31 * time.Minute, 45 * time.Minute, 59 * time.Minute} {
		if err := f.store.SetState(context.Background(), 4663, db.StatePruneFrontier, baseTime.Add(2*time.Hour+m).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		runActivity(t, f)
	}
	if len(rpc.headerCalls) != calls {
		t.Fatalf("a frontier moving inside an hour read %d batches", len(rpc.headerCalls)-calls)
	}
	if err := f.store.SetState(context.Background(), 4663, db.StatePruneFrontier, baseTime.Add(3*time.Hour+time.Minute).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	runActivity(t, f)
	if r := bucketActivity(t, store, db.Resolution1h, baseTime.Add(2*time.Hour)); r == nil || r.Txs != 120 {
		t.Fatalf("the hour once the frontier passed it: %+v", r)
	}
}
