package api

import (
	"context"
	"testing"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/model"
)

func TestLiveAndBlocksServeActivity(t *testing.T) {
	ctx := context.Background()
	store := seed(t)
	ts := newServer(t, store)
	live := func() (snap model.LiveSnapshot, status int) {
		resp, body := get(t, ts, "/api/v1/networks/robinhood/live")
		if resp.StatusCode == 200 {
			decode(t, body, &snap)
		}
		return snap, resp.StatusCode
	}
	if snap, status := live(); status != 200 || snap.Activity != nil || snap.FastFeed != nil {
		t.Fatalf("a collector that has written no activity: %d %+v", status, snap.Activity)
	}
	row := `{"activity":{"collectTips":true,"minute":{"txs":3,"tipsWei":"7"},"hour":null,"hourSince":null,"topContracts":[]},"fastFeed":{"token":"WETH","price":"700","totals":null}}`
	if err := store.SetState(ctx, robinhood, db.StateLiveActivity, row); err != nil {
		t.Fatal(err)
	}
	snap, status := live()
	if status != 200 || snap.Activity == nil || !*snap.Activity.CollectTips || snap.Activity.Minute.TipsWei != "7" || snap.Activity.Hour != nil || snap.FastFeed == nil || snap.FastFeed.Price != "700" {
		t.Fatalf("live: %d %+v %+v", status, snap.Activity, snap.FastFeed)
	}
	if err := store.SetState(ctx, robinhood, db.StateLiveActivity, "{"); err != nil {
		t.Fatal(err)
	}
	if _, status := live(); status != 500 {
		t.Fatalf("a corrupt checkpoint was served: %d", status)
	}

	rows, err := store.RecentBlocks(ctx, robinhood, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("recent blocks: %d %v", len(rows), err)
	}
	record := activity.New()
	record.Add(activity.Tx{From: activity.Address{1}, To: activity.Address{2}, GasUsed: 100, PosterGas: 10, BaseFee: 20, GasPrice: 25})
	rows[0].Activity = db.Activity{Record: record}
	if err := store.UpsertBlocks(ctx, rows); err != nil {
		t.Fatal(err)
	}
	_, body := get(t, ts, "/api/v1/networks/robinhood/blocks?limit=2")
	var points []model.BlockPoint
	decode(t, body, &points)
	if len(points) != 2 || points[0].Activity == nil || *points[0].Activity != (model.BlockActivity{Txs: 1, Tipped: 1, TipsWei: "450", TipMax: "5"}) || points[1].Activity != nil {
		t.Fatalf("blocks: %+v", points)
	}
}
