package api

import (
	"context"
	"database/sql"
	"math/big"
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
	if _, resp := activitySeries(t, s, "?range=all"); resp.StatusCode != 400 {
		t.Fatalf("unknown range: %d", resp.StatusCode)
	}
	ts := newServer(t, s)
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
