package collector

import (
	"context"
	"database/sql"
	"encoding/json"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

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
		{Contract: contract, BlockNumber: 1005, LogIndex: 2, Buyer: "0xb", Round: 7, Price: big.NewInt(700), Tickets: 4, Wanted: 6, KeyHash: "0xk"},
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
	if ff := snap.FastFeed; ff.NextPrice == nil || *ff.NextPrice != "700" || ff.NextPriceMax == nil || *ff.NextPriceMax != "7218" || ff.HoldersEndAt != "2023-11-14T22:43:20Z" || ff.UpdateQueued ||
		ff.Active == nil || ff.Active.Tickets != 0 || len(ff.Recent) != 1 || ff.Recent[0].Buyer != "0xb" || *ff.Recent[0].Wanted != 6 {
		t.Fatalf("fast feed forecast: %+v", ff)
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

// TestNotificationFits holds the largest payload a tick can carry under the 8,000 bytes Postgres allows.
func TestNotificationFits(t *testing.T) {
	wei, hash, addr := strings.Repeat("9", 26), "0x"+strings.Repeat("f", 64), "0x"+strings.Repeat("f", 40)
	big64, version, now := uint64(1<<53), uint64(61), "2026-12-23T11:00:00Z"
	window := &model.ActivityWindow{}
	fillStrings(reflect.ValueOf(window).Elem(), wei)
	snap := model.LiveSnapshot{ChainID: big64, SampledAt: now, ArbOSVersion: &version, ReplayFidelity: "unverified", EthUsd: &model.EthUsd{Price: "123456.78", At: now, Source: "coingecko"},
		L1: &model.L1{}, Accounts: &model.Accounts{}, Activity: &model.Activity{Minute: window, Hour: window, HourSince: &now}, FastFeed: &model.FastFeed{}}
	for range 6 {
		snap.Constraints = append(snap.Constraints, model.Constraint{Target: big64, Window: big64, Backlog: big64, ExponentBips: 1 << 53})
	}
	for range liveContracts {
		snap.Activity.TopContracts = append(snap.Activity.TopContracts, model.ContractActivity{})
		last := &snap.Activity.TopContracts[len(snap.Activity.TopContracts)-1]
		fillStrings(reflect.ValueOf(last).Elem(), wei)
		last.Address = &addr
	}
	fillStrings(reflect.ValueOf(snap.L1).Elem(), wei)
	fillStrings(reflect.ValueOf(snap.Accounts).Elem(), wei)
	fillStrings(reflect.ValueOf(snap.FastFeed).Elem(), wei)
	snap.FastFeed.Contract, snap.FastFeed.Active = addr, &model.FastFeedSeats{Tickets: big64, Buyers: big64}
	snap.FastFeed.Totals = &model.FastFeedTotals{Tickets: big64, Buyers: big64, Revenue: wei, DayRevenue: wei}
	for range liveSales {
		snap.FastFeed.Recent = append(snap.FastFeed.Recent, model.TicketSale{At: now, TxHash: hash, LogIndex: 1000, Buyer: addr, Round: big64, Price: wei, Tickets: big64, Wanted: &big64})
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes", len(raw))
	if len(raw) > 7_500 {
		t.Fatalf("the largest tick payload is %d bytes", len(raw))
	}
}

// The slow loop wakes inside its interval to read the round after the one that ends in it.
func TestSlowLoopReadsTheNextRound(t *testing.T) {
	ctx := context.Background()
	rpc := newFakeRPC(1000)
	f := newTestFollower(t, rpc, dbtest.New())
	var slept []time.Duration
	f.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	f.cfg.SlowInterval = time.Minute
	wait := func(untilEnd time.Duration) int {
		t.Helper()
		slept = nil
		f.fastFeed.round = &nitro.FastFeedRound{Number: 6, End: uint64(f.now().Add(untilEnd).Unix())}
		before := rpc.calledTimes("FastFeedRound")
		if err := f.waitSlow(ctx); err != nil {
			t.Fatal(err)
		}
		return rpc.calledTimes("FastFeedRound") - before
	}
	if n := wait(20 * time.Second); n != 1 || f.fastFeed.round.Number != 7 || len(slept) != 2 || slept[0] <= 20*time.Second || slept[0]+slept[1] != time.Minute {
		t.Fatalf("%d reads, round %d, slept %v", n, f.fastFeed.round.Number, slept)
	}
	for _, untilEnd := range []time.Duration{time.Hour, -time.Hour} {
		if n := wait(untilEnd); n != 0 || len(slept) != 1 || slept[0] != time.Minute {
			t.Fatalf("a round ending in %s: %d reads, slept %v", untilEnd, n, slept)
		}
	}
	rpc.errs["FastFeedRound"] = errRPC
	if n := wait(20 * time.Second); n != 1 || f.fastFeed.round.Number != 6 || len(slept) != 2 {
		t.Fatalf("a failed read: %d reads, round %d, slept %v", n, f.fastFeed.round.Number, slept)
	}
	f.sleep = func(context.Context, time.Duration) error { return context.Canceled }
	f.fastFeed.round.End = uint64(f.now().Add(20 * time.Second).Unix())
	if err := f.waitSlow(ctx); err == nil {
		t.Fatal("a canceled wait went on")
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
		if r.TS.Unix() <= 0 || r.Tickets != 2 || r.Wanted.Int64 != 2 || !r.KeyHash.Valid {
			t.Fatalf("purchase: %+v", r)
		}
	}
	calls := rpc.calledTimes("TicketLogs")
	if err := f.scanFastFeed(ctx); err != nil || rpc.calledTimes("TicketLogs") != calls {
		t.Fatalf("a scan at the head read logs again: %v", err)
	}

	// Sales stored before orders were kept are completed without hiding the totals, or a header call each.
	forget := func() {
		for k, r := range store.TicketRows {
			r.Wanted, r.KeyHash = sql.NullInt64{}, sql.NullString{}
			store.TicketRows[k] = r
		}
		f.ticketsReread = 0
	}
	forget()
	headers := rpc.calledTimes("HeaderByNumber")
	if err := f.scanFastFeed(ctx); err != nil || rpc.calledTimes("HeaderByNumber") != headers || rpc.calledTimes("TicketLogs") != calls+2 {
		t.Fatalf("completing read %d headers and %d chunks: %v", rpc.calledTimes("HeaderByNumber")-headers, rpc.calledTimes("TicketLogs")-calls, err)
	}
	for _, r := range store.TicketRows {
		if r.Wanted.Int64 != 2 || !r.KeyHash.Valid {
			t.Fatalf("not completed: %+v", r)
		}
	}
	// Logs that no longer hold a sale are read once, not on every turn.
	forget()
	logs := rpc.ticketLogs
	rpc.ticketLogs = nil
	for range 2 {
		if err := f.scanFastFeed(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := rpc.calledTimes("TicketLogs"); n != calls+4 {
		t.Fatalf("missing sales were looked for %d times", n-calls-2)
	}
	rpc.ticketLogs = logs
	for _, method := range []string{"TicketTimes", "IncompleteTicket", "InsertTicketPurchases"} {
		forget()
		store.SetFailure(method, true)
		if err := f.scanFastFeed(ctx); err == nil {
			t.Fatalf("a failing %s was swallowed", method)
		}
		store.SetFailure(method, false)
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

// fillStrings sets every string of a struct and what it points to, and every number to a long one.
func fillStrings(v reflect.Value, s string) {
	for i := range v.NumField() {
		fld := v.Field(i)
		if fld.Kind() == reflect.Pointer {
			fld.Set(reflect.New(fld.Type().Elem()))
			fld = fld.Elem()
		}
		switch {
		case fld.Kind() == reflect.String:
			fld.SetString(s)
		case fld.CanUint():
			fld.SetUint(1 << 53)
		case fld.Kind() == reflect.Struct:
			fillStrings(fld, s)
		}
	}
}
