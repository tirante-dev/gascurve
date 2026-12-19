package dbtest

import (
	"context"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
)

// SetActivity records activity on stored rows of the same hash that have none.
func (m *MemStore) SetActivity(_ context.Context, chainID uint64, blocks []db.Block) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("SetActivity"); err != nil {
		return err
	}
	for _, in := range blocks {
		b, ok := m.BlockRows[chainID][in.Number]
		if !ok || b.Hash != in.Hash || b.Activity.Record != nil {
			continue
		}
		b.Activity = in.Activity
		m.BlockRows[chainID][in.Number] = b
	}
	return nil
}

func (m *MemStore) BlockActivity(_ context.Context, chainID uint64, from, to time.Time) ([]db.Activity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("BlockActivity"); err != nil {
		return nil, err
	}
	var out []db.Activity
	for _, b := range m.sortedBlocks(chainID) {
		if b.TS.After(from) && !b.TS.After(to) {
			out = append(out, b.Activity)
		}
	}
	return out, nil
}

func (m *MemStore) ActivityBuckets(_ context.Context, chainID uint64, resolution string, from, to time.Time) ([]db.ActivityBucket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("ActivityBuckets"); err != nil {
		return nil, err
	}
	var out []db.ActivityBucket
	for _, b := range m.BucketRows {
		if b.ChainID == chainID && b.Resolution == resolution && !b.BucketStart.Before(from) && b.BucketStart.Before(to) {
			out = append(out, db.ActivityBucket{Start: b.BucketStart, Blocks: b.Blocks, Activity: b.Activity})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

func (m *MemStore) PruneMinuteActivity(_ context.Context, chainID uint64, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("PruneMinuteActivity"); err != nil {
		return 0, err
	}
	var n int64
	for k, b := range m.BucketRows {
		if b.ChainID == chainID && b.Resolution == db.Resolution1m && b.BucketStart.Before(before) && b.Activity.Record != nil {
			b.Activity = db.Activity{}
			m.BucketRows[k] = b
			n++
		}
	}
	return n, nil
}

func (m *MemStore) InsertTicketPurchases(_ context.Context, rows []db.TicketPurchase) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("InsertTicketPurchases"); err != nil {
		return err
	}
	for _, r := range rows {
		key := fmt.Sprintf("%d/%d/%d", r.ChainID, r.BlockNumber, r.LogIndex)
		if _, ok := m.TicketRows[key]; !ok {
			m.TicketRows[key] = r
		}
	}
	return nil
}

func (m *MemStore) TicketTotals(_ context.Context, chainID, round uint64, since time.Time) (db.TicketTotals, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketTotals"); err != nil {
		return db.TicketTotals{}, err
	}
	out := db.TicketTotals{Revenue: db.NewWei(nil), DayRevenue: db.NewWei(nil)}
	buyers := map[string]bool{}
	for _, r := range m.TicketRows {
		if r.ChainID != chainID {
			continue
		}
		paid := new(big.Int).Mul(r.Price.BigInt(), new(big.Int).SetUint64(r.Tickets))
		out.Tickets += r.Tickets
		out.Revenue.Add(out.Revenue.Int, paid)
		buyers[r.Buyer] = true
		if r.Round == round {
			out.RoundTickets += r.Tickets
		}
		if r.TS.After(since) {
			out.DayRevenue.Add(out.DayRevenue.Int, paid)
		}
	}
	out.Buyers = uint64(len(buyers))
	return out, nil
}
