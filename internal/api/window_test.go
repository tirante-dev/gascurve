package api

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/db/dbtest"
	"github.com/tirante-dev/gascurve/internal/model"
)

func windowQuery(from, to time.Time) string {
	return fmt.Sprintf("?range=24h&from=%d&to=%d", from.Unix(), to.Unix())
}

func TestWindowRejectsWhatIsNotAWindow(t *testing.T) {
	ts := newServer(t, historyStore(t))
	for _, path := range []string{"series", "batches", "l1", "activity"} {
		for _, q := range []string{"from=1", "to=5", "from=a&to=5", "from=1&to=b", "from=5&to=5", "from=6&to=5", "from=-1&to=5", "from=&to=",
			fmt.Sprintf("from=%d&to=%d", now.Unix()+1, now.Unix()+60)} {
			if resp, _ := get(t, ts, "/api/v1/networks/pga/"+path+"?"+q); resp.StatusCode != 400 {
				t.Errorf("%s?%s: %d", path, q, resp.StatusCode)
			}
		}
	}
}

func TestWindowRangeResolution(t *testing.T) {
	ctx := context.Background()
	store := historyStore(t)
	pick := func(from time.Time, span time.Duration) seriesRange {
		t.Helper()
		rng, err := windowRange(ctx, store, historyChain, timeWindow{from: from, to: from.Add(span)}, now)
		if err != nil {
			t.Fatal(err)
		}
		return rng
	}
	recent := now.Add(-time.Hour)
	if got := pick(recent, time.Minute); got.resolution != db.Resolution1m {
		t.Fatalf("no block rows at all: %q", got.resolution)
	}
	if err := store.UpsertBlocks(ctx, []db.Block{{ChainID: historyChain, Number: 1, TS: recent}}); err != nil {
		t.Fatal(err)
	}
	month := now.Add(-100 * 24 * time.Hour)
	for _, tc := range []struct {
		from time.Time
		span time.Duration
		want string
	}{
		{recent, 10 * time.Minute, ""},
		{recent, time.Hour, ""},
		{recent.Add(-time.Second), 10 * time.Minute, db.Resolution1m},
		{month, maxMinuteWindow, db.Resolution1m},
		{month, maxMinuteWindow + time.Second, db.Resolution15m},
		{month, maxQuarterWindow, db.Resolution15m},
		{month, maxQuarterWindow + time.Second, db.Resolution1h},
	} {
		if got := pick(tc.from, tc.span); got.resolution != tc.want || got.name != rangeCustom {
			t.Errorf("%s from %s: %q %q", tc.span, tc.from, got.name, got.resolution)
		}
	}
	store.SetFailure("OldestBlock", true)
	if resp, _ := get(t, newServer(t, store), "/api/v1/networks/pga/series"+windowQuery(recent, now)); resp.StatusCode != 500 {
		t.Fatalf("a failed oldest block: %d", resp.StatusCode)
	}
}

func TestWindowWidensToWholeStepsAndStopsAtNow(t *testing.T) {
	at := now.Truncate(time.Hour).Add(20*time.Minute + 30*time.Second)
	got := timeWindow{from: at.Add(-90 * time.Second), to: at.Add(-10 * time.Second)}.widen(time.Minute, at)
	if !got.from.Equal(at.Add(-90*time.Second)) || !got.to.Equal(at.Add(time.Second)) {
		t.Fatalf("widened to %s..%s", got.from, got.to)
	}
	whole := timeWindow{from: at.Truncate(time.Hour).Add(-time.Hour), to: at.Truncate(time.Hour)}
	if got := whole.widen(time.Hour, at); got != whole {
		t.Fatalf("a whole window moved to %s..%s", got.from, got.to)
	}
}

func windowSeries(t *testing.T, store db.Store, query string) (model.Series, reply) {
	t.Helper()
	resp, body := get(t, newServer(t, store), "/api/v1/networks/robinhood/series"+query)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out model.Series
	decode(t, body, &out)
	return out, resp
}

func TestSeriesWindowHoldsOnlyWhatFallsInsideIt(t *testing.T) {
	ctx := context.Background()
	store := dbtest.New()
	if err := store.UpsertNetwork(ctx, db.Network{ChainID: robinhood, Name: "robinhood", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	day := now.Truncate(24*time.Hour).AddDate(0, 0, -3)
	for i := range 10 {
		start := day.Add(time.Duration(i) * time.Minute)
		if err := store.FoldBuckets(ctx, []db.Bucket{{ChainID: robinhood, Resolution: db.Resolution1m, BucketStart: start, Blocks: 1, GasUsed: 100, PosterGas: sql.NullInt64{Valid: true},
			FeesWei: db.WeiFromUint64(1000), PosterFeesWei: db.NullWeiFromUint64(0), BaseFeeMin: db.WeiFromUint64(1), BaseFeeAvg: db.WeiFromUint64(2), BaseFeeMax: db.WeiFromUint64(3),
			BaseFeeSum: db.NullWeiFromUint64(2), LastBlock: uint64(i + 1)}}); err != nil {
			t.Fatal(err)
		}
	}
	for i, at := range []time.Time{day.Add(-time.Hour), day.Add(4 * time.Minute), day.Add(8 * time.Minute)} {
		if _, err := store.InsertConstraintSet(ctx, db.ConstraintSet{ChainID: robinhood, EffectiveBlock: uint64(i), EffectiveAt: at, Source: model.SourceOwnerAction,
			Constraints: db.JSONB(`[{"target":60000000,"window":9,"startingBacklog":0}]`)}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.InsertOwnerActions(ctx, []db.OwnerAction{{ChainID: robinhood, BlockNumber: uint64(i + 1), TxHash: fmt.Sprintf("0x%d", i), TS: at, Method: "setGasPricingConstraints", Selector: "0x1"}}); err != nil {
			t.Fatal(err)
		}
	}
	from, to := day.Add(3*time.Minute+30*time.Second), day.Add(6*time.Minute+10*time.Second)
	out, resp := windowSeries(t, store, windowQuery(from, to))
	if out.Range != rangeCustom || out.Resolution != db.Resolution1m || resp.Header.Get("Cache-Control") != cacheHistory {
		t.Fatalf("window %q at %q, cache %q", out.Range, out.Resolution, resp.Header.Get("Cache-Control"))
	}
	if start, end := day.Add(3*time.Minute).Unix(), day.Add(7*time.Minute).Unix(); out.From != start || out.To != end || len(out.Points) != 4 || out.Points[0].T != start {
		t.Fatalf("window %d..%d with %d points", out.From, out.To, len(out.Points))
	}
	if len(out.OwnerActions) != 1 || len(out.ConstraintSets) != 2 {
		t.Fatalf("%d owner actions, %d sets", len(out.OwnerActions), len(out.ConstraintSets))
	}
}

func TestSeriesWindowReadsBlocksExactly(t *testing.T) {
	store := seed(t)
	from, to := now.Add(-20*time.Second), now.Add(-10*time.Second)
	if err := store.UpsertBlocks(context.Background(), []db.Block{{ChainID: robinhood, Number: 1, TS: now.Add(-2 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	out, resp := windowSeries(t, store, windowQuery(from, to))
	if out.Resolution != resolutionBlock || out.From != from.Unix() || out.To != to.Unix() || resp.Header.Get("Cache-Control") != cacheHour {
		t.Fatalf("window %d..%d at %q", out.From, out.To, out.Resolution)
	}
	if len(out.Points) == 0 {
		t.Fatal("no blocks in the window")
	}
	for _, p := range out.Points {
		if p.T < from.Unix() || p.T >= to.Unix() {
			t.Fatalf("a block at %d outside %d..%d", p.T, from.Unix(), to.Unix())
		}
	}
	ts := newServer(t, store)
	_, body := get(t, ts, "/api/v1/networks/robinhood/batches"+windowQuery(now.Add(-590*time.Second), now))
	var batches model.BatchSeries
	decode(t, body, &batches)
	if batches.Range != rangeCustom || len(batches.Points) != 2 || batches.From != now.Add(-590*time.Second).Unix() {
		t.Fatalf("batches %+v", batches)
	}
	_, body = get(t, ts, "/api/v1/networks/robinhood/l1"+windowQuery(now.Add(-10*time.Minute), now))
	var l1 model.L1Series
	decode(t, body, &l1)
	if l1.Range != rangeCustom || len(l1.Points) != 1 || l1.To != now.Unix() {
		t.Fatalf("l1 %+v", l1)
	}
}

// Several blocks in a second would stack on one instant of a chart drawn this close, so they are folded.
func TestSeriesWindowFoldsBlocksThatShareASecond(t *testing.T) {
	ctx := context.Background()
	store := dbtest.New()
	if err := store.UpsertNetwork(ctx, db.Network{ChainID: robinhood, Name: "robinhood", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	start := now.Add(-time.Hour)
	blocks := make([]db.Block, 0, 6000)
	for i := range uint64(6000) {
		blocks = append(blocks, db.Block{ChainID: robinhood, Number: i + 1, TS: start.Add(time.Duration(i/2) * time.Second), GasUsed: 10,
			PosterGas: sql.NullInt64{Valid: true}, BaseFee: db.WeiFromUint64(100 + i%2)})
	}
	if err := store.UpsertBlocks(ctx, blocks); err != nil {
		t.Fatal(err)
	}
	out, _ := windowSeries(t, store, windowQuery(start, start.Add(time.Minute)))
	if out.Resolution != resolutionSecond || len(out.Points) != 60 || out.SpreadSeconds != nil {
		t.Fatalf("a minute at %q in %d points", out.Resolution, len(out.Points))
	}
	if p := out.Points[0]; p.Blocks != 2 || p.GasPerSecond != 20 || p.BaseFeeMin != "100" || p.BaseFeeMax != "101" || p.ComputeGasPerSecondMin != nil || p.Completeness != model.SeriesComplete {
		t.Fatalf("a folded second: %+v", p)
	}
	if out, _ := windowSeries(t, store, windowQuery(start, start.Add(50*time.Minute))); out.Resolution != resolutionStepped || len(out.Points) != 600 {
		t.Fatalf("fifty minutes at %q in %d points", out.Resolution, len(out.Points))
	}
}

func foldMinutes(t *testing.T, s *dbtest.MemStore, resolution string, start time.Time, blocks int64, a db.Activity) {
	t.Helper()
	if err := s.FoldBuckets(context.Background(), []db.Bucket{{
		ChainID: historyChain, Resolution: resolution, BucketStart: start, Blocks: blocks, GasUsed: 100, PosterGas: sql.NullInt64{Valid: true},
		FeesWei: db.WeiFromUint64(1), PosterFeesWei: db.NullWeiFromUint64(0), BaseFeeMin: db.WeiFromUint64(1), BaseFeeAvg: db.WeiFromUint64(1),
		BaseFeeMax: db.WeiFromUint64(1), BaseFeeSum: db.NullWeiFromUint64(1), Activity: a,
	}}); err != nil {
		t.Fatal(err)
	}
}

func TestActivityWindowTotalsOnlyItsSteps(t *testing.T) {
	s := historyStore(t)
	hour := now.Truncate(time.Hour).Add(-5 * time.Hour)
	foldMinutes(t, s, db.Resolution1m, hour, 10, tipped(9, 1))
	foldMinutes(t, s, db.Resolution1m, hour.Add(2*time.Minute), 10, tipped(3, 2))
	foldMinutes(t, s, db.Resolution1m, hour.Add(4*time.Minute), 10, tipped(9, 3))
	out, resp := activitySeries(t, s, windowQuery(hour.Add(90*time.Second), hour.Add(200*time.Second)))
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != cacheHistory || out.Range != rangeCustom || out.Step != 60 {
		t.Fatalf("window: %d %+v", resp.StatusCode, out)
	}
	if out.Start != hour.Add(time.Minute).Unix() || out.End != hour.Add(4*time.Minute).Unix() {
		t.Fatalf("window %d..%d", out.Start, out.End)
	}
	if len(out.Points) != 1 || out.Total == nil || out.Total.Txs != 3 || len(out.TopContracts) != 1 {
		t.Fatalf("a neighbor leaked in: %+v", out)
	}
}

func TestActivityWindowFallsBackToQuartersPastTheMinutes(t *testing.T) {
	s := historyStore(t)
	hour := now.Truncate(time.Hour).Add(-20 * 24 * time.Hour)
	foldMinutes(t, s, db.Resolution1m, hour.Add(2*time.Minute), 10, db.Activity{})
	foldMinutes(t, s, db.Resolution15m, hour, 150, tipped(3, 2))
	q := windowQuery(hour.Add(time.Minute), hour.Add(10*time.Minute))
	out, _ := activitySeries(t, s, q)
	if out.Resolution != db.Resolution15m || out.Start != hour.Unix() || out.End != hour.Add(15*time.Minute).Unix() || out.Total == nil {
		t.Fatalf("pruned minutes: %+v", out)
	}
	foldMinutes(t, s, db.Resolution15m, hour.Add(15*time.Minute), 150, db.Activity{})
	if out, _ := activitySeries(t, s, windowQuery(hour.Add(16*time.Minute), hour.Add(20*time.Minute))); out.Resolution != db.Resolution1m {
		t.Fatalf("quarters that know no more: %+v", out)
	}
}

func TestActivityWindowSteps(t *testing.T) {
	from := now.Truncate(24*time.Hour).AddDate(-1, 0, 0)
	for _, tc := range []struct{ span, step time.Duration }{
		{time.Hour, time.Minute}, {6 * time.Hour, 5 * time.Minute}, {24 * time.Hour, 15 * time.Minute},
		{7 * 24 * time.Hour, time.Hour}, {30 * 24 * time.Hour, 6 * time.Hour}, {90 * 24 * time.Hour, 24 * time.Hour},
	} {
		if got := activityWindowRange(timeWindow{from: from, to: from.Add(tc.span)}, now); got.step != tc.step {
			t.Errorf("%s: step %s", tc.span, got.step)
		}
	}
}
