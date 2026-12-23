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

func (m *MemStore) FirstBucket(_ context.Context, chainID uint64, resolution string) (time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("FirstBucket"); err != nil {
		return time.Time{}, false, err
	}
	var first time.Time
	found := false
	for _, b := range m.BucketRows {
		if b.ChainID == chainID && b.Resolution == resolution && b.Blocks > 0 && (!found || b.BucketStart.Before(first)) {
			first, found = b.BucketStart.UTC(), true
		}
	}
	return first, found, nil
}

func (m *MemStore) NewestActivityGap(_ context.Context, chainID uint64, from, to, minutesFrom time.Time) (time.Time, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("NewestActivityGap"); err != nil {
		return time.Time{}, false, err
	}
	var newest time.Time
	found := false
	for _, b := range m.BucketRows {
		if b.ChainID != chainID || b.Blocks <= 0 || b.Activity.Record != nil || b.BucketStart.Before(from) || !b.BucketStart.Before(to) {
			continue
		}
		if b.Resolution == db.Resolution1m && b.BucketStart.Before(minutesFrom) {
			continue
		}
		if !found || b.BucketStart.After(newest) {
			newest, found = b.BucketStart.UTC(), true
		}
	}
	return newest, found, nil
}

func (m *MemStore) FillActivity(_ context.Context, chainID uint64, resolution string, fills []db.ActivityFill) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("FillActivity"); err != nil {
		return err
	}
	for _, f := range fills {
		if f.Activity.Record == nil {
			continue
		}
		for k, b := range m.BucketRows {
			if b.ChainID == chainID && b.Resolution == resolution && b.BucketStart.Equal(f.Start) && b.Blocks == f.Blocks && b.Activity.Record == nil {
				b.Activity = f.Activity
				m.BucketRows[k] = b
			}
		}
	}
	return nil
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

func (m *MemStore) TicketBuckets(_ context.Context, chainID uint64, from, to time.Time, step time.Duration) ([]db.TicketBucket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketBuckets"); err != nil {
		return nil, err
	}
	steps := map[time.Time]*db.TicketBucket{}
	buyers := map[time.Time]map[string]bool{}
	for _, r := range m.TicketRows {
		if r.ChainID != chainID || r.TS.Before(from) || !r.TS.Before(to) {
			continue
		}
		t := time.Unix(r.TS.Unix()/int64(step/time.Second)*int64(step/time.Second), 0).UTC()
		b := steps[t]
		if b == nil {
			b = &db.TicketBucket{T: t, Revenue: db.NewWei(nil), PriceMin: db.NewWei(new(big.Int).Set(r.Price.BigInt())), PriceMax: db.NewWei(new(big.Int).Set(r.Price.BigInt()))}
			steps[t], buyers[t] = b, map[string]bool{}
		}
		b.Tickets += r.Tickets
		b.Revenue.Add(b.Revenue.Int, new(big.Int).Mul(r.Price.BigInt(), new(big.Int).SetUint64(r.Tickets)))
		if r.Price.BigInt().Cmp(b.PriceMin.BigInt()) < 0 {
			b.PriceMin = db.NewWei(new(big.Int).Set(r.Price.BigInt()))
		}
		if r.Price.BigInt().Cmp(b.PriceMax.BigInt()) > 0 {
			b.PriceMax = db.NewWei(new(big.Int).Set(r.Price.BigInt()))
		}
		buyers[t][r.Buyer] = true
	}
	out := make([]db.TicketBucket, 0, len(steps))
	for t, b := range steps {
		b.Buyers = uint64(len(buyers[t]))
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T.Before(out[j].T) })
	return out, nil
}
