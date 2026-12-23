package api

import (
	"context"
	"database/sql"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/db/dbtest"
	"github.com/tirante-dev/gascurve/internal/model"
)

const historyChain = uint64(7)

// tipped is a record of txs transactions to contract, each tipping one wei per gas over 100 gas.
func tipped(txs int, contract byte) db.Activity {
	r := activity.New()
	for i := 0; i < txs; i++ {
		r.Add(activity.Tx{From: activity.Address{byte(i)}, To: activity.Address{contract}, GasUsed: 100, BaseFee: 10, GasPrice: 11})
	}
	return db.Activity{Record: r}
}

func historyStore(t *testing.T) *dbtest.MemStore {
	t.Helper()
	s := dbtest.New()
	if err := s.UpsertNetwork(context.Background(), db.Network{ChainID: historyChain, Name: "pga", DisplayName: "PGA", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return s
}

func foldActivityBucket(t *testing.T, s *dbtest.MemStore, start time.Time, blocks int64, a db.Activity) {
	t.Helper()
	if err := s.FoldBuckets(context.Background(), []db.Bucket{{
		ChainID: historyChain, Resolution: db.Resolution1h, BucketStart: start, Blocks: blocks, GasUsed: 100, PosterGas: sql.NullInt64{Valid: true},
		FeesWei: db.WeiFromUint64(1), PosterFeesWei: db.NullWeiFromUint64(0), BaseFeeMin: db.WeiFromUint64(1), BaseFeeAvg: db.WeiFromUint64(1),
		BaseFeeMax: db.WeiFromUint64(1), BaseFeeSum: db.NullWeiFromUint64(1), Activity: a,
	}}); err != nil {
		t.Fatal(err)
	}
}

func activitySeries(t *testing.T, s *dbtest.MemStore, query string) (model.ActivitySeries, reply) {
	t.Helper()
	ts := newServer(t, s)
	resp, body := get(t, ts, "/api/v1/networks/pga/activity"+query)
	var out model.ActivitySeries
	if resp.StatusCode == 200 {
		decode(t, body, &out)
	}
	return out, resp
}

func TestActivitySeriesMergesKnownBucketsAndMarksUnknownOnes(t *testing.T) {
	s := historyStore(t)
	hour := now.Truncate(time.Hour)
	foldActivityBucket(t, s, hour.Add(-3*time.Hour), 10, tipped(3, 1))
	foldActivityBucket(t, s, hour.Add(-2*time.Hour), 10, db.Activity{})
	foldActivityBucket(t, s, hour.Add(-time.Hour), 20, tipped(2, 2))
	out, resp := activitySeries(t, s, "?range=7d")
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != cacheHistory {
		t.Fatalf("status %d, cache %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if out.Range != "7d" || out.Resolution != db.Resolution1h || out.Step != 3600 || len(out.Points) != 3 {
		t.Fatalf("series %+v", out)
	}
	if out.Points[1].Activity != nil || out.Points[0].Activity == nil || out.Points[0].Activity.Txs != 3 || out.Points[2].Activity.Tipped != 2 {
		t.Fatalf("points %+v", out.Points)
	}
	if out.Blocks != 40 || out.KnownBlocks != 30 || out.Total == nil || out.Total.Txs != 5 || out.Total.TipsWei != "500" {
		t.Fatalf("total %+v over %d of %d blocks", out.Total, out.KnownBlocks, out.Blocks)
	}
	if len(out.TopContracts) != 2 || out.TopContracts[0].TipsWei != "300" {
		t.Fatalf("top contracts %+v", out.TopContracts)
	}
	if out.FastFeed != nil {
		t.Fatal("a chain the collector described no ticket contract for has Fast Feed sales")
	}
}

func TestActivitySeriesStepIsUnknownWhenAnyBucketInItIs(t *testing.T) {
	s := historyStore(t)
	day := now.Truncate(24 * time.Hour)
	foldActivityBucket(t, s, day.Add(-48*time.Hour), 10, tipped(1, 1))
	foldActivityBucket(t, s, day.Add(-47*time.Hour), 10, tipped(1, 1))
	foldActivityBucket(t, s, day.Add(-24*time.Hour), 10, tipped(1, 1))
	foldActivityBucket(t, s, day.Add(-23*time.Hour), 10, db.Activity{})
	foldActivityBucket(t, s, day.Add(-22*time.Hour), 0, db.Activity{})
	out, _ := activitySeries(t, s, "?range=90d")
	if len(out.Points) != 2 || out.Points[0].Blocks != 20 || out.Points[0].Activity == nil || out.Points[0].Activity.Txs != 2 {
		t.Fatalf("points %+v", out.Points)
	}
	if out.Points[1].Activity != nil || out.Points[1].Blocks != 20 {
		t.Fatalf("a day with an unknown hour: %+v", out.Points[1])
	}
}

func TestActivitySeriesCarriesFastFeedSales(t *testing.T) {
	ctx := context.Background()
	s := historyStore(t)
	if err := s.SetState(ctx, historyChain, db.StateLiveActivity, `{"activity":null,"fastFeed":{"token":"USDG","decimals":6,"totals":{"tickets":4}}}`); err != nil {
		t.Fatal(err)
	}
	hour := now.Truncate(time.Hour)
	if err := s.InsertTicketPurchases(ctx, []db.TicketPurchase{
		{ChainID: historyChain, BlockNumber: 1, TS: hour.Add(-90 * time.Minute), Buyer: "0xa", Price: db.NewWei(big.NewInt(17)), Tickets: 2},
		{ChainID: historyChain, BlockNumber: 2, TS: hour.Add(-80 * time.Minute), Buyer: "0xb", Price: db.NewWei(big.NewInt(19)), Tickets: 1},
		{ChainID: historyChain, BlockNumber: 3, TS: hour.Add(-10 * time.Minute), Buyer: "0xa", Price: db.NewWei(big.NewInt(21)), Tickets: 1},
	}); err != nil {
		t.Fatal(err)
	}
	out, _ := activitySeries(t, s, "?range=7d")
	if out.FastFeed == nil || out.FastFeed.Token != "USDG" || out.FastFeed.Decimals != 6 || len(out.FastFeed.Points) != 2 {
		t.Fatalf("fast feed %+v", out.FastFeed)
	}
	if p := out.FastFeed.Points[0]; p.Tickets != 3 || p.Buyers != 2 || p.Revenue != "53" || p.PriceMin != "17" || p.PriceMax != "19" {
		t.Fatalf("first step %+v", p)
	}
	if out.Total != nil || len(out.Points) != 0 || len(out.TopContracts) != 0 {
		t.Fatalf("a range with no buckets: %+v", out)
	}
}

func TestActivitySeriesRanges(t *testing.T) {
	s := historyStore(t)
	out, resp := activitySeries(t, s, "")
	if resp.StatusCode != 200 || out.Range != "24h" || out.Resolution != db.Resolution15m {
		t.Fatalf("default range: %d %+v", resp.StatusCode, out)
	}
	if out, resp := activitySeries(t, s, "?range=1h"); resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != cacheHour || out.Step != 60 {
		t.Fatalf("hour range: %d %+v", resp.StatusCode, out)
	}
	for _, rng := range []string{"7d", "30d", "90d", "all"} {
		if out, resp := activitySeries(t, s, "?range="+rng); resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != cacheHistory || out.Range != rng || out.Resolution != db.Resolution1h {
			t.Fatalf("%s range: %d %+v", rng, resp.StatusCode, out)
		}
	}
	ts := newServer(t, s)
	if resp, body := get(t, ts, "/api/v1/networks/pga/activity?range=2y"); resp.StatusCode != 400 || !strings.Contains(string(body), "1h, 24h, 7d, 30d, 90d, all") {
		t.Fatalf("unknown range: %d %s", resp.StatusCode, body)
	}
	if resp, _ := get(t, ts, "/api/v1/networks/nope/activity"); resp.StatusCode != 404 {
		t.Fatalf("unknown network: %d", resp.StatusCode)
	}
}

func TestActivitySeriesReportsStoreFailures(t *testing.T) {
	for _, method := range []string{"ActivityBuckets", "TicketBuckets", "GetState"} {
		t.Run(method, func(t *testing.T) {
			s := historyStore(t)
			if err := s.SetState(context.Background(), historyChain, db.StateLiveActivity, `{"fastFeed":{"token":"USDG","totals":{}}}`); err != nil {
				t.Fatal(err)
			}
			s.SetFailure(method, true)
			if _, resp := activitySeries(t, s, "?range=7d"); resp.StatusCode != 500 {
				t.Fatalf("status %d", resp.StatusCode)
			}
		})
	}
	s := historyStore(t)
	if err := s.SetState(context.Background(), historyChain, db.StateLiveActivity, "{"); err != nil {
		t.Fatal(err)
	}
	if _, resp := activitySeries(t, s, "?range=7d"); resp.StatusCode != 500 {
		t.Fatalf("a corrupt checkpoint: %d", resp.StatusCode)
	}
}

func withFastFeed(t *testing.T, s *dbtest.MemStore, sales ...time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := s.SetState(ctx, historyChain, db.StateLiveActivity, `{"activity":null,"fastFeed":{"token":"USDG","decimals":6,"totals":{"tickets":1}}}`); err != nil {
		t.Fatal(err)
	}
	for i, ts := range sales {
		if err := s.InsertTicketPurchases(ctx, []db.TicketPurchase{
			{ChainID: historyChain, BlockNumber: uint64(i + 1), TS: ts, Buyer: "0xa", Price: db.NewWei(big.NewInt(17)), Tickets: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActivitySeriesAllStartsAtTheFirstBucket(t *testing.T) {
	s := historyStore(t)
	day := now.Truncate(24 * time.Hour)
	foldActivityBucket(t, s, day.Add(-48*time.Hour+3*time.Hour), 10, tipped(1, 1))
	foldActivityBucket(t, s, day.Add(-48*time.Hour+5*time.Hour), 10, tipped(1, 1))
	foldActivityBucket(t, s, day.Add(-24*time.Hour), 10, tipped(2, 2))
	withFastFeed(t, s, day.Add(-48*time.Hour+4*time.Hour), now.Add(-time.Hour))
	out, resp := activitySeries(t, s, "?range=all")
	if resp.StatusCode != 200 || out.Range != "all" || out.Step != 86400 {
		t.Fatalf("all: %d %+v", resp.StatusCode, out)
	}
	if out.Start != day.Add(-48*time.Hour).Unix() || out.End != now.Unix()+1 {
		t.Fatalf("all window %d..%d", out.Start, out.End)
	}
	if len(out.Points) != 2 || out.Points[0].T != out.Start || out.Points[0].Blocks != 20 || out.Points[1].Blocks != 10 || out.Blocks != 30 {
		t.Fatalf("all points %+v", out.Points)
	}
	if out.FastFeed == nil || len(out.FastFeed.Points) != 2 || out.FastFeed.Points[0].T != out.Start || out.FastFeed.Points[1].T != day.Unix() {
		t.Fatalf("all fast feed %+v", out.FastFeed)
	}
}

func TestActivitySeriesAllWidensALongSpanToWeeks(t *testing.T) {
	s := historyStore(t)
	first := now.Add(-(maxActivitySteps + 1) * 24 * time.Hour).Truncate(time.Hour)
	foldActivityBucket(t, s, first, 10, tipped(1, 1))
	foldActivityBucket(t, s, now.Truncate(time.Hour), 10, tipped(1, 1))
	withFastFeed(t, s, now.Add(-time.Minute))
	out, _ := activitySeries(t, s, "?range=all")
	const week = int64(7 * 24 * 3600)
	if out.Step != week || out.Start%week != 0 || out.Start > first.Unix() || first.Unix()-out.Start >= week {
		t.Fatalf("a long span: step %d from %d, first bucket %d", out.Step, out.Start, first.Unix())
	}
	thisWeek := now.Unix() / week * week
	if len(out.Points) != 2 || out.Points[1].T != thisWeek || out.FastFeed == nil || len(out.FastFeed.Points) != 1 || out.FastFeed.Points[0].T != thisWeek {
		t.Fatalf("activity and sales disagree on the week: %+v %+v", out.Points, out.FastFeed)
	}
}

func TestActivitySeriesAllBeforeAnyBucket(t *testing.T) {
	s := historyStore(t)
	foldActivityBucket(t, s, now.Add(-time.Hour), 0, db.Activity{})
	out, resp := activitySeries(t, s, "?range=all")
	if resp.StatusCode != 200 || out.Start != now.Unix()+1 || out.End != out.Start || out.Step != 86400 || len(out.Points) != 0 {
		t.Fatalf("nothing indexed: %d %+v", resp.StatusCode, out)
	}
	s.SetFailure("FirstBucket", true)
	if _, resp := activitySeries(t, s, "?range=all"); resp.StatusCode != 500 {
		t.Fatalf("a failed first bucket: %d", resp.StatusCode)
	}
}

func TestEpochFloorAlignsToTheUnixEpoch(t *testing.T) {
	week := 7 * 24 * time.Hour
	thursday := time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)
	if got := epochFloor(thursday.Add(5*24*time.Hour+time.Hour), week); !got.Equal(thursday) {
		t.Fatalf("week floor %v", got)
	}
	if got := epochFloor(time.Unix(-1, 0), time.Hour); got.Unix() != -3600 {
		t.Fatalf("before the epoch %v", got)
	}
}

func TestActivitySeriesWaitsForTheSalesScan(t *testing.T) {
	ctx := context.Background()
	s := historyStore(t)
	if err := s.SetState(ctx, historyChain, db.StateLiveActivity, `{"activity":null,"fastFeed":{"token":"USDG","decimals":6,"totals":null}}`); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertTicketPurchases(ctx, []db.TicketPurchase{
		{ChainID: historyChain, BlockNumber: 1, TS: now.Add(-time.Hour), Buyer: "0xa", Price: db.NewWei(big.NewInt(17)), Tickets: 2},
	}); err != nil {
		t.Fatal(err)
	}
	if out, _ := activitySeries(t, s, "?range=7d"); out.FastFeed != nil {
		t.Fatalf("a partial scan was served as history: %+v", out.FastFeed)
	}
}

func TestActivitySeriesEndsOnAWholeSecond(t *testing.T) {
	rng := activityRanges[rangeHour]
	at := time.Date(2026, 12, 18, 12, 0, 0, 500_000_000, time.UTC)
	out, err := buildActivitySeries(context.Background(), historyStore(t), historyChain, rng, at)
	if err != nil {
		t.Fatal(err)
	}
	if out.End != at.Unix()+1 || out.Start != at.Add(-time.Hour).Truncate(time.Minute).Unix() {
		t.Fatalf("window %d..%d", out.Start, out.End)
	}
}

// spanStore records the span of every ActivityBuckets read.
type spanStore struct {
	*dbtest.MemStore
	spans []time.Duration
}

func (s *spanStore) ActivityBuckets(ctx context.Context, chainID uint64, resolution string, from, to time.Time) ([]db.ActivityBucket, error) {
	s.spans = append(s.spans, to.Sub(from))
	return s.MemStore.ActivityBuckets(ctx, chainID, resolution, from, to)
}

func TestActivitySeriesReadsALongSpanInBoundedParts(t *testing.T) {
	s := &spanStore{MemStore: historyStore(t)}
	first := now.Add(-400 * 24 * time.Hour).Truncate(time.Hour)
	foldActivityBucket(t, s.MemStore, first, 10, tipped(1, 1))
	foldActivityBucket(t, s.MemStore, now.Add(-200*24*time.Hour).Truncate(time.Hour), 10, tipped(1, 2))
	foldActivityBucket(t, s.MemStore, now.Truncate(time.Hour), 10, tipped(2, 3))
	out, err := buildActivitySeries(context.Background(), s, historyChain, activityRanges[rangeAll], now)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.spans) < 2 {
		t.Fatalf("400 days in one read: %v", s.spans)
	}
	for _, span := range s.spans {
		if span > maxActivitySteps*time.Hour || span%(24*time.Hour) != 0 && span != s.spans[len(s.spans)-1] {
			t.Fatalf("a read of %v: past the bound or splitting a step", span)
		}
	}
	if len(out.Points) != 3 || out.Blocks != 30 || out.KnownBlocks != 30 || out.Total == nil || out.Total.Txs != 4 {
		t.Fatalf("parts lost a step: %+v", out)
	}
}

func TestActivitySeriesAllAheadOfTheClockIsEmpty(t *testing.T) {
	s := historyStore(t)
	foldActivityBucket(t, s, now.Add(2*time.Hour).Truncate(time.Hour), 10, tipped(1, 1))
	out, resp := activitySeries(t, s, "?range=all")
	if resp.StatusCode != 200 || out.Start != out.End || len(out.Points) != 0 {
		t.Fatalf("a bucket ahead of the clock: %d %+v", resp.StatusCode, out)
	}
}
