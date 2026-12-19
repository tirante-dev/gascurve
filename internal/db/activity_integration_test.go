//go:build integration

package db

import (
	"bytes"
	"context"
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
