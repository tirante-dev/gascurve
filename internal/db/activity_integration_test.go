//go:build integration

package db

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/tirante-dev/gascurve/internal/activity"
)

func tippedRecord(n uint64) Activity {
	r := activity.New()
	r.Add(activity.Tx{From: activity.Address{byte(n)}, To: activity.Address{1}, GasUsed: 100 + n, BaseFee: 10, GasPrice: 10 + n%3})
	return Activity{r}
}

func sameActivity(t *testing.T, what string, got, want Activity) {
	t.Helper()
	if got.Record == nil || want.Record == nil {
		if got.Record != want.Record {
			t.Fatalf("%s: known %t, want known %t", what, got.Record != nil, want.Record != nil)
		}
		return
	}
	a, _ := got.Encode()
	b, _ := want.Encode()
	if !bytes.Equal(a, b) {
		t.Fatalf("%s: %+v, want %+v", what, got.Record, want.Record)
	}
}

// TestIntegrationActivity checks every way activity reaches a bucket against the merge of its blocks.
func TestIntegrationActivity(t *testing.T) {
	p := openIntegration(t)
	ctx := context.Background()
	if err := p.UpsertNetwork(ctx, Network{ChainID: testChain, Name: "a", DisplayName: "A", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 17, 17, 0, 0, 0, time.UTC)
	const blocks = 120
	rows := make([]Block, blocks)
	for i := range rows {
		n := uint64(i)
		rows[i] = Block{ChainID: testChain, Number: 100 + n, Hash: fmt.Sprintf("0x%x", n), TS: base.Add(time.Duration(i) * 30 * time.Second),
			GasUsed: 1, TxCount: 1, BaseFee: WeiFromUint64(10), PricingVersion: PricingFull, Activity: tippedRecord(n)}
	}
	merged := func(from, to int) Activity {
		parts := make([]Activity, 0, to-from)
		for _, b := range rows[from:to] {
			parts = append(parts, b.Activity)
		}
		return MergeActivity(parts...)
	}
	rebuild := func(with []Block) {
		t.Helper()
		for _, res := range ResolutionOrder {
			if err := p.RebuildBuckets(ctx, testChain, res, BucketStarts(with, res)); err != nil {
				t.Fatal(err)
			}
		}
	}
	bucket := func(res string, start time.Time) Activity {
		t.Helper()
		got, err := p.ActivityBuckets(ctx, testChain, res, start, start.Add(time.Second))
		if err != nil || len(got) != 1 {
			t.Fatalf("%s bucket at %s: %+v %v", res, start, got, err)
		}
		return got[0].Activity
	}

	// Block 3 arrives without receipts: its minute, quarter and hour are unknown and nothing else is.
	lacking := rows[3]
	rows[3].Activity = Activity{}
	if err := p.UpsertBlocks(ctx, rows); err != nil {
		t.Fatal(err)
	}
	rebuild(rows)
	sameActivity(t, "first minute", bucket(Resolution1m, base), merged(0, 2))
	sameActivity(t, "minute lacking a block", bucket(Resolution1m, base.Add(time.Minute)), Activity{})
	sameActivity(t, "quarter lacking a block", bucket(Resolution15m, base), Activity{})
	sameActivity(t, "second quarter", bucket(Resolution15m, base.Add(15*time.Minute)), merged(30, 60))
	sameActivity(t, "hour lacking a block", bucket(Resolution1h, base), Activity{})

	// The repair fills it, but only on the row it was read from, and only once.
	rows[3] = lacking
	replaced := lacking
	replaced.Hash = "0xother"
	if err := p.SetActivity(ctx, testChain, []Block{replaced}); err != nil {
		t.Fatal(err)
	}
	if got, err := p.BlocksAfter(ctx, testChain, 102, 1); err != nil || got[0].Activity.Record != nil {
		t.Fatalf("activity of a replaced block was written: %+v %v", got, err)
	}
	again := rows[4]
	again.Activity = tippedRecord(77)
	if err := p.SetActivity(ctx, testChain, []Block{lacking, again}); err != nil {
		t.Fatal(err)
	}
	rebuild(rows[3:4])
	sameActivity(t, "repaired quarter", bucket(Resolution15m, base), merged(0, 30))
	sameActivity(t, "repaired hour", bucket(Resolution1h, base), merged(0, blocks))
	window, err := p.BlockActivity(ctx, testChain, base, base.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	sameActivity(t, "window", MergeActivity(window...), merged(1, 5))
	if recent, err := p.RecentBlocks(ctx, testChain, 1); err != nil || recent[0].Activity.Record == nil {
		t.Fatalf("recent blocks carry activity: %+v %v", recent, err)
	}

	// The backfill folds partial buckets in: a new key, then onto it, then a part that is unknown.
	old := base.Add(-24 * time.Hour)
	fold := func(a Activity) {
		t.Helper()
		b := NewBucketBuilder(testChain, Resolution1h, old)
		b.Add(Block{ChainID: testChain, TS: old, BaseFee: WeiFromUint64(10), PricingVersion: PricingFull, Activity: a}, rows[0].PosterGas)
		if err := p.FoldBuckets(ctx, []Bucket{b.Bucket()}); err != nil {
			t.Fatal(err)
		}
	}
	fold(rows[0].Activity)
	sameActivity(t, "new fold", bucket(Resolution1h, old), merged(0, 1))
	fold(rows[1].Activity)
	sameActivity(t, "second fold", bucket(Resolution1h, old), merged(0, 2))
	fold(Activity{})
	sameActivity(t, "unknown fold", bucket(Resolution1h, old), Activity{})

	// Pruning clears old minutes and leaves the wider buckets.
	if n, err := p.PruneMinuteActivity(ctx, testChain, base.Add(10*time.Minute)); err != nil || n != 10 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	sameActivity(t, "pruned minute", bucket(Resolution1m, base), Activity{})
	sameActivity(t, "kept hour", bucket(Resolution1h, base), merged(0, blocks))
}

func TestIntegrationTicketPurchases(t *testing.T) {
	p := openIntegration(t)
	ctx := context.Background()
	if err := p.UpsertNetwork(ctx, Network{ChainID: testChain, Name: "a", DisplayName: "A", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 17, 17, 0, 0, 0, time.UTC)
	if got, err := p.TicketTotals(ctx, testChain, 1, now); err != nil || got.Tickets != 0 || got.Revenue.String() != "0" {
		t.Fatalf("no sales: %+v %v", got, err)
	}
	row := func(block uint64, at time.Time, buyer string, round, price, tickets uint64) TicketPurchase {
		return TicketPurchase{ChainID: testChain, BlockNumber: block, LogIndex: 1, TxHash: "0x1", TS: at, Buyer: buyer, Round: round, Price: WeiFromUint64(price), Tickets: tickets}
	}
	sales := []TicketPurchase{row(1, now.Add(-48*time.Hour), "a", 1, 10, 2), row(2, now, "b", 2, 20, 1), row(3, now, "a", 2, 20, 3)}
	// The live path and the scan both record a sale: the second write changes nothing.
	for range 2 {
		if err := p.InsertTicketPurchases(ctx, sales); err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.TicketTotals(ctx, testChain, 2, now.Add(-24*time.Hour))
	if err != nil || got.Tickets != 6 || got.Revenue.String() != "100" || got.Buyers != 2 || got.RoundTickets != 4 || got.DayRevenue.String() != "80" {
		t.Fatalf("totals: %+v %v", got, err)
	}
	if err := p.RewindAfter(ctx, testChain, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := p.TicketTotals(ctx, testChain, 2, now); err != nil || got.Tickets != 3 {
		t.Fatalf("after a rewind: %+v %v", got, err)
	}
}

// TestIntegrationTicketRounds checks the per-round and per-buyer sums, and that a purchase stored before
// orders recorded what they asked for is completed by the rescan and by nothing after it.
func TestIntegrationTicketRounds(t *testing.T) {
	p := openIntegration(t)
	ctx := context.Background()
	if err := p.UpsertNetwork(ctx, Network{ChainID: testChain, Name: "a", DisplayName: "A", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 17, 17, 0, 0, 0, time.UTC)
	row := func(block uint64, buyer string, round, price, tickets uint64) TicketPurchase {
		return TicketPurchase{ChainID: testChain, BlockNumber: block, LogIndex: 1, TxHash: "0x1", TS: base.Add(time.Duration(round) * time.Hour),
			Buyer: buyer, Round: round, Price: WeiFromUint64(price), Tickets: tickets}
	}
	// a holds 3 then buys 1 and 1: both renewed. b skips round 2, so round 3 renews nothing of its own.
	sales := []TicketPurchase{row(1, "a", 1, 10, 3), row(2, "b", 1, 10, 1), row(3, "a", 2, 20, 1), row(4, "a", 2, 20, 1), row(5, "b", 3, 30, 2), row(6, "c", 3, 30, 5)}
	if err := p.InsertTicketPurchases(ctx, sales); err != nil {
		t.Fatal(err)
	}
	if n, err := p.TicketBuyerTotals(ctx, testChain, 1, 9); err != nil || n.Keys.Valid || n.Buyers != 3 {
		t.Fatalf("keys before the rescan: %+v %v", n, err)
	}
	if block, ok, err := p.IncompleteTicket(ctx, testChain, 2); err != nil || !ok || block != 2 {
		t.Fatalf("first incomplete sale: %d %t %v", block, ok, err)
	}
	for i := range sales {
		sales[i].Wanted = sql.NullInt64{Int64: int64(sales[i].Tickets), Valid: true}
		sales[i].KeyHash = sql.NullString{String: "k" + sales[i].Buyer, Valid: true}
	}
	sales[5].Wanted.Int64 = 9
	// An endpoint can answer with the same log twice.
	if err := p.InsertTicketPurchases(ctx, append(sales, sales[0])); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := p.IncompleteTicket(ctx, testChain, 0); err != nil || ok {
		t.Fatalf("incomplete sales after the reread: %t %v", ok, err)
	}
	sales[5].Wanted.Int64 = 100
	if err := p.InsertTicketPurchases(ctx, sales[5:]); err != nil {
		t.Fatal(err)
	}
	rounds, err := p.TicketRounds(ctx, testChain, 2, 9, 6)
	if err != nil || len(rounds) != 2 {
		t.Fatalf("rounds: %+v %v", rounds, err)
	}
	if r := rounds[0]; r.Round != 2 || r.Tickets != 2 || r.Buyers != 1 || r.Renewed != 2 || r.Price.String() != "20" || r.Revenue.String() != "40" || r.Wanted.Int64 != 2 || !r.FirstSale.Equal(base.Add(2*time.Hour)) {
		t.Fatalf("round 2: %+v", r)
	}
	if r := rounds[1]; r.Tickets != 7 || r.Buyers != 2 || r.Renewed != 0 || r.Wanted.Int64 != 8 {
		t.Fatalf("round 3: %+v", r)
	}
	if at, err := p.TicketTimes(ctx, testChain, 2, 3); err != nil || len(at) != 2 || !at[3].Equal(base.Add(2*time.Hour)) {
		t.Fatalf("times: %v %v", at, err)
	}
	if s, err := p.TicketSpan(ctx, testChain, base.Add(2*time.Hour)); err != nil || s.First.Int64 != 1 || s.Since.Int64 != 2 || s.Last.Int64 != 3 {
		t.Fatalf("span: %+v %v", s, err)
	}
	if s, err := p.TicketSpan(ctx, testChain, base.Add(9*time.Hour)); err != nil || !s.First.Valid || s.Since.Valid {
		t.Fatalf("span with no recent sale: %+v %v", s, err)
	}
	if n, err := p.TicketBuyerTotals(ctx, testChain, 2, 9); err != nil || n.Buyers != 3 || n.NewBuyers != 1 || n.Keys.Int64 != 3 {
		t.Fatalf("buyers: %+v %v", n, err)
	}
	buyers, err := p.TicketBuyers(ctx, testChain, 1, 9, 2)
	if err != nil || len(buyers) != 2 || buyers[0].Buyer != "c" || buyers[1].Buyer != "a" || buyers[1].Tickets != 5 || buyers[1].Rounds != 2 || buyers[1].Spent.String() != "70" || buyers[1].LastRound != 2 {
		t.Fatalf("top buyers: %+v %v", buyers, err)
	}
	// Bounded above, round 3 and its buyer c are out of every answer.
	if rounds, err := p.TicketRounds(ctx, testChain, 2, 3, 6); err != nil || len(rounds) != 1 || rounds[0].Round != 2 || rounds[0].Renewed != 2 {
		t.Fatalf("rounds up to 3: %+v %v", rounds, err)
	}
	if n, err := p.TicketBuyerTotals(ctx, testChain, 1, 3); err != nil || n.Buyers != 2 || n.NewBuyers != 2 || n.Keys.Int64 != 2 {
		t.Fatalf("buyers up to round 3: %+v %v", n, err)
	}
	if b, err := p.TicketBuyers(ctx, testChain, 1, 3, 9); err != nil || len(b) != 2 || b[0].Buyer != "a" || b[1].Buyer != "b" || b[1].Tickets != 1 {
		t.Fatalf("top buyers up to round 3: %+v %v", b, err)
	}
	if w, err := p.TicketWindow(ctx, testChain, base.Add(2*time.Hour), base.Add(3*time.Hour)); err != nil || w.Before.Int64 != 1 || w.First.Int64 != 2 || w.Last.Int64 != 2 || w.After.Int64 != 3 {
		t.Fatalf("window: %+v %v", w, err)
	}
	if c, err := p.SeatCost(ctx, testChain, 1, 3); err != nil || c.Rounds != 2 || c.Cost.String() != "30" {
		t.Fatalf("seat cost: %+v %v", c, err)
	}
	recent, err := p.RecentTickets(ctx, testChain, 2)
	if err != nil || len(recent) != 2 || recent[0].BlockNumber != 6 || recent[0].Sale(200).Tickets != 5 || *recent[0].Sale(200).Wanted != 9 || *recent[0].Sale(2).Wanted != 5 {
		t.Fatalf("recent: %+v %v", recent, err)
	}
	if got, err := p.TicketTotals(ctx, testChain, 2, base); err != nil || got.PrevTickets != 4 || got.PrevBuyers != 2 {
		t.Fatalf("seats held during round 2: %+v %v", got, err)
	}
}

// TestIntegrationFillActivity checks that the activity backfill finds the newest bucket missing a
// record and writes one only where the bucket has none and counted exactly the blocks merged.
func TestIntegrationFillActivity(t *testing.T) {
	p := openIntegration(t)
	ctx := context.Background()
	if err := p.UpsertNetwork(ctx, Network{ChainID: testChain, Name: "a", DisplayName: "A", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 9, 23, 17, 0, 0, 0, time.UTC)
	rows := make([]Block, 0, 240)
	for i := 0; i < 240; i++ {
		rows = append(rows, Block{ChainID: testChain, Number: uint64(i), Hash: fmt.Sprintf("0x%x", i), TS: base.Add(time.Duration(i) * 30 * time.Second),
			GasUsed: 1, TxCount: 1, BaseFee: WeiFromUint64(10), PricingVersion: PricingFull})
	}
	if err := p.FoldBuckets(ctx, FoldBlocks(rows, func(uint64) sql.NullInt64 { return sql.NullInt64{} })); err != nil {
		t.Fatal(err)
	}
	gap := func(from, to, minutes time.Time) (time.Time, bool) {
		t.Helper()
		got, ok, err := p.NewestActivityGap(ctx, testChain, from, to, minutes)
		if err != nil {
			t.Fatal(err)
		}
		return got, ok
	}
	end := base.Add(2 * time.Hour)
	if got, ok := gap(base, end, base); !ok || !got.Equal(base.Add(time.Hour+59*time.Minute)) {
		t.Fatalf("newest gap %v %t", got, ok)
	}
	// Minutes before the cutoff do not count: the newest gap is then the last quarter.
	if got, ok := gap(base, end, end); !ok || !got.Equal(base.Add(time.Hour+45*time.Minute)) {
		t.Fatalf("newest gap without minutes %v %t", got, ok)
	}

	second := base.Add(time.Hour)
	fills := []ActivityFill{
		{Start: second, Blocks: 120, Activity: tippedRecord(1)},
		{Start: base, Blocks: 119, Activity: tippedRecord(2)},
	}
	if err := p.FillActivity(ctx, testChain, Resolution1h, fills); err != nil {
		t.Fatal(err)
	}
	hours, err := p.ActivityBuckets(ctx, testChain, Resolution1h, base, end)
	if err != nil || len(hours) != 2 {
		t.Fatalf("hours %+v %v", hours, err)
	}
	sameActivity(t, "a bucket counted differently", hours[0].Activity, Activity{})
	sameActivity(t, "a matching bucket", hours[1].Activity, tippedRecord(1))
	if first, ok, err := p.FirstBucket(ctx, testChain, Resolution1h); err != nil || !ok || !first.Equal(base) {
		t.Fatalf("first hour %v %t %v", first, ok, err)
	}
	if _, ok, err := p.FirstBucket(ctx, testChain+1000, Resolution1h); err != nil || ok {
		t.Fatalf("a chain without buckets has no first: %t %v", ok, err)
	}

	// A record already stored is never replaced, and an unknown one is never written.
	fills = []ActivityFill{{Start: second, Blocks: 120, Activity: tippedRecord(3)}, {Start: base, Blocks: 120}}
	if err := p.FillActivity(ctx, testChain, Resolution1h, fills); err != nil {
		t.Fatal(err)
	}
	hours, err = p.ActivityBuckets(ctx, testChain, Resolution1h, base, end)
	if err != nil {
		t.Fatal(err)
	}
	sameActivity(t, "a stored record", hours[1].Activity, tippedRecord(1))
	sameActivity(t, "an unknown fill", hours[0].Activity, Activity{})
	if got, ok := gap(second, end, end); !ok || !got.Equal(second.Add(45*time.Minute)) {
		t.Fatalf("a filled hour still counts its unfilled quarters: %v %t", got, ok)
	}
	if err := p.FillActivity(ctx, testChain, Resolution1h, nil); err != nil {
		t.Fatal(err)
	}
}

// TestIntegrationTicketBuckets checks the step alignment and the sums the history endpoint reads.
func TestIntegrationTicketBuckets(t *testing.T) {
	p := openIntegration(t)
	ctx := context.Background()
	if err := p.UpsertNetwork(ctx, Network{ChainID: testChain, Name: "a", DisplayName: "A", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC)
	if err := p.InsertTicketPurchases(ctx, []TicketPurchase{
		{ChainID: testChain, BlockNumber: 1, TxHash: "0x1", TS: day.Add(time.Hour), Buyer: "0xa", Round: 1, Price: WeiFromUint64(17_000_000), Tickets: 2},
		{ChainID: testChain, BlockNumber: 2, TxHash: "0x2", TS: day.Add(23 * time.Hour), Buyer: "0xa", Round: 1, Price: WeiFromUint64(19_000_000), Tickets: 1},
		{ChainID: testChain, BlockNumber: 3, TxHash: "0x3", TS: day.Add(25 * time.Hour), Buyer: "0xb", Round: 2, Price: WeiFromUint64(21_000_000), Tickets: 5},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := p.TicketBuckets(ctx, testChain, day, day.Add(48*time.Hour), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].T.Equal(day) || !got[1].T.Equal(day.Add(24*time.Hour)) {
		t.Fatalf("steps %+v", got)
	}
	if b := got[0]; b.Tickets != 3 || b.Buyers != 1 || b.Revenue.String() != "53000000" || b.PriceMin.String() != "17000000" || b.PriceMax.String() != "19000000" {
		t.Fatalf("first day %+v", b)
	}
	if b := got[1]; b.Tickets != 5 || b.Buyers != 1 || b.Revenue.String() != "105000000" {
		t.Fatalf("second day %+v", b)
	}
}
