package collector

import (
	"context"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/db/dbtest"
	"github.com/tirante-dev/gascurve/internal/model"
	"github.com/tirante-dev/gascurve/internal/nitro"
)

// busyBlock tips from a few wallets and contracts of its own, so windows have something to rank.
func busyBlock(n uint64) *activity.Record {
	r := activity.New()
	for i := range uint64(5) {
		r.Add(activity.Tx{From: activity.Address{1, byte(n), byte(i)}, To: activity.Address{2, byte(i)}, GasUsed: 1_000_000, BaseFee: 20_000_000, GasPrice: 20_000_000 + i*1_000_000_000_000, Swap: i == 1, Failed: i == 2})
	}
	r.Add(activity.Tx{From: activity.Address{1}, Create: true, GasUsed: 100, BaseFee: 1, GasPrice: 2})
	return r
}

func tickSnapshot(t *testing.T, store *dbtest.MemStore) (snap model.LiveSnapshot, size int) {
	t.Helper()
	for i := len(store.Notifications) - 1; i >= 0; i-- {
		if n := store.Notifications[i]; n.Channel == db.ChannelLive {
			if err := json.Unmarshal([]byte(n.Payload), &snap); err != nil {
				t.Fatal(err)
			}
			return snap, len(n.Payload)
		}
	}
	t.Fatal("no tick was notified")
	return snap, 0
}

func TestTickCarriesActivity(t *testing.T) {
	ctx := context.Background()
	rpc := newFakeRPC(1000)
	rpc.activity, rpc.collectTips = busyBlock, true
	store := dbtest.New()
	f := newTestFollower(t, rpc, store)
	if err := f.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if snap, _ := tickSnapshot(t, store); snap.Activity == nil || snap.Activity.CollectTips != nil || snap.FastFeed != nil {
		t.Fatalf("before the slow loop the setting and the sale are unknown: %+v", snap.Activity)
	}
	if err := f.SlowTick(ctx); err != nil {
		t.Fatal(err)
	}
	// A sale in the next block shows on the tick that carries it, not at the next slow read.
	contract := nitro.FastFeedContracts[4663].Address
	rpc.mu.Lock()
	rpc.head = 1009
	rpc.tickets = map[uint64][]nitro.TicketPurchase{1005: {
		{Contract: strings.ToUpper(contract[2:]), BlockNumber: 1005, LogIndex: 1, Round: 7, Price: big.NewInt(1), Tickets: 99},
		{Contract: contract, BlockNumber: 1005, LogIndex: 2, Buyer: "0xb", Round: 7, Price: big.NewInt(700), Tickets: 4},
	}}
	rpc.mu.Unlock()
	if err := f.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	snap, size := tickSnapshot(t, store)
	a := snap.Activity
	if a.CollectTips == nil || !*a.CollectTips || a.Minute == nil || a.Hour == nil || a.HourSince == nil {
		t.Fatalf("activity: %+v", a)
	}
	if w := a.Minute; w.Txs != 60 || w.Tipped != 50 || w.TippedFailed != 10 || w.Creates != 10 || w.Tippers != 41 {
		t.Fatalf("minute: %+v", w)
	}
	if p := a.Minute.TipPrice; p == nil || p.Max != "4000000000000" || p.P25 == p.P75 {
		t.Fatalf("tip prices: %+v", p)
	}
	if len(a.TopContracts) != liveContracts || *a.TopContracts[0].Address != "0x0204000000000000000000000000000000000000" || a.TopContracts[4].Address != nil {
		t.Fatalf("top contracts: %+v", a.TopContracts)
	}
	if ff := snap.FastFeed; ff == nil || ff.RoundSold != 4 || ff.Price != "700" || ff.Token != "WETH" || ff.Totals == nil || ff.Totals.Revenue != "2800" || ff.Totals.Buyers != 1 {
		t.Fatalf("fast feed: %+v %+v", ff, ff.Totals)
	}
	// Postgres refuses a notification of 8,000 bytes, which would fail the tick.
	if size > 6_000 {
		t.Fatalf("the tick payload is %d bytes", size)
	}
	var kept model.LiveActivity
	if err := json.Unmarshal([]byte(store.StateRows[stateKeyOf(t, store, db.StateLiveActivity)]), &kept); err != nil || kept.Activity.Minute.Txs != 60 || kept.FastFeed == nil {
		t.Fatalf("checkpoint for /live: %+v %v", kept, err)
	}

	// One block without aggregated receipts makes the windows over it unknown, not smaller.
	rpc.mu.Lock()
	rpc.head = 1010
	rpc.activity = func(uint64) *activity.Record { return nil }
	rpc.mu.Unlock()
	if err := f.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if snap, _ := tickSnapshot(t, store); snap.Activity.Minute != nil || snap.Activity.Hour != nil || snap.Activity.HourSince != nil || len(snap.Activity.TopContracts) != 0 {
		t.Fatalf("windows over an unknown block: %+v", snap.Activity)
	}
}

func stateKeyOf(t *testing.T, store *dbtest.MemStore, name string) string {
	t.Helper()
	for k := range store.StateRows {
		if strings.HasSuffix(k, name) {
			return k
		}
	}
	t.Fatalf("no %s checkpoint", name)
	return ""
}

func ticketLogAt(block, at uint64) nitro.Log {
	w := func(v uint64) []byte { return new(big.Int).SetUint64(v).FillBytes(make([]byte, 32)) }
	h := func(v uint64) string { return nitro.EncodeHex(w(v)) }
	return nitro.Log{BlockNumber: block, BlockTimestamp: at, LogIndex: 1, TxHash: "0x1", Topics: []string{nitro.EventTopic(nitro.SigTicketsPurchased), h(9), h(7), h(1)}, Data: append(append(w(700), w(2)...), w(2)...)}
}

func TestTicketScan(t *testing.T) {
	ctx := context.Background()
	first := nitro.FastFeedContracts[4663].FirstBlock
	rpc := newFakeRPC(first + 250_000)
	rpc.ticketLogs = []nitro.Log{ticketLogAt(first+5, 0), ticketLogAt(first+150_000, 1_700_000_000)}
	store := dbtest.New()
	f := newTestFollower(t, rpc, store)

	// While the live path is behind, a turn reads one chunk and leaves the totals unannounced.
	f.behind.Store(1 << 20)
	if err := f.scanFastFeed(ctx); err != nil {
		t.Fatal(err)
	}
	if len(store.TicketRows) != 1 || f.fastFeed.scanned {
		t.Fatalf("yielding turn: %d purchases, scanned %t", len(store.TicketRows), f.fastFeed.scanned)
	}
	f.behind.Store(0)
	if err := f.scanFastFeed(ctx); err != nil {
		t.Fatal(err)
	}
	if len(store.TicketRows) != 2 || !f.fastFeed.scanned {
		t.Fatalf("second turn: %d purchases, scanned %t", len(store.TicketRows), f.fastFeed.scanned)
	}
	for _, r := range store.TicketRows {
		if r.TS.Unix() <= 0 || r.Tickets != 2 {
			t.Fatalf("purchase: %+v", r)
		}
	}
	calls := rpc.calledTimes("TicketLogs")
	if err := f.scanFastFeed(ctx); err != nil || rpc.calledTimes("TicketLogs") != calls {
		t.Fatalf("a scan at the head read logs again: %v", err)
	}

	if err := store.SetState(ctx, 4663, db.StateFastFeedCursor, "x"); err != nil {
		t.Fatal(err)
	}
	if err := f.scanFastFeed(ctx); err == nil {
		t.Fatal("an unreadable cursor was accepted")
	}
	if err := store.DeleteState(ctx, 4663, db.StateFastFeedCursor); err != nil {
		t.Fatal(err)
	}
	rpc.errs["TicketLogs"] = errRPC
	if err := f.scanFastFeed(ctx); err == nil {
		t.Fatal("a failed log read was swallowed")
	}
	rpc.errs["FastFeedRound"] = errRPC
	if err := f.sampleFastFeed(ctx); err == nil {
		t.Fatal("a failed round read was swallowed")
	}
	rpc.errs["CollectsTips"] = errRPC
	if err := f.sampleTips(ctx); err == nil || f.collectTips != nil {
		t.Fatal("a failed read decided whether tips are collected")
	}
}

func TestRepairFillsActivity(t *testing.T) {
	ctx := context.Background()
	rpc := newFakeRPC(1000)
	store := dbtest.New()
	rows := seedBlocksWithoutPosterGas(t, rpc, store, 900, 903)
	for i := range rows {
		rows[i].PosterGas.Valid = true
	}
	if err := store.UpsertBlocks(ctx, rows); err != nil {
		t.Fatal(err)
	}
	rpc.activity = busyBlock
	f := repairFollower(t, rpc, store)
	if status, err := f.RepairStep(ctx); err != nil || status != RepairProgressed {
		t.Fatalf("repair: %v %v", status, err)
	}
	for _, r := range rows {
		if got := store.BlockRows[4663][r.Number]; got.Activity.Record == nil || got.Activity.Txs != 6 {
			t.Fatalf("block %d was not repaired: %+v", r.Number, got.Activity)
		}
	}
}
