package dbtest

import (
	"context"
	"database/sql"
	"fmt"
	"math/big"
	"slices"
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
		if old, ok := m.TicketRows[key]; ok && !old.Wanted.Valid {
			old.Wanted, old.KeyHash = r.Wanted, r.KeyHash
			m.TicketRows[key] = old
		} else if !ok {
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
	buyers, prev := map[string]bool{}, map[string]bool{}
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
		if r.Round+1 == round {
			out.PrevTickets += r.Tickets
			prev[r.Buyer] = true
		}
		if r.TS.After(since) {
			out.DayRevenue.Add(out.DayRevenue.Int, paid)
		}
	}
	out.Buyers, out.PrevBuyers = uint64(len(buyers)), uint64(len(prev))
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

// tickets lists a chain's purchases in block order. The caller holds the lock.
func (m *MemStore) tickets(chainID uint64) []db.TicketPurchase {
	var out []db.TicketPurchase
	for _, r := range m.TicketRows {
		if r.ChainID == chainID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BlockNumber != out[j].BlockNumber {
			return out[i].BlockNumber < out[j].BlockNumber
		}
		return out[i].LogIndex < out[j].LogIndex
	})
	return out
}

func paidFor(r db.TicketPurchase) *big.Int {
	return new(big.Int).Mul(r.Price.BigInt(), new(big.Int).SetUint64(r.Tickets))
}

func (m *MemStore) RecentTickets(_ context.Context, chainID uint64, limit int) ([]db.TicketPurchase, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("RecentTickets"); err != nil {
		return nil, err
	}
	out := m.tickets(chainID)
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

func (m *MemStore) TicketSpan(_ context.Context, chainID uint64, since time.Time) (db.TicketSpan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketSpan"); err != nil {
		return db.TicketSpan{}, err
	}
	var out db.TicketSpan
	lower := func(v *sql.NullInt64, round uint64) {
		if !v.Valid || int64(round) < v.Int64 {
			*v = sql.NullInt64{Int64: int64(round), Valid: true}
		}
	}
	for _, r := range m.tickets(chainID) {
		lower(&out.First, r.Round)
		out.Last = sql.NullInt64{Int64: max(out.Last.Int64, int64(r.Round)), Valid: true}
		if !r.TS.Before(since) {
			lower(&out.Since, r.Round)
		}
	}
	return out, nil
}

func (m *MemStore) TicketWindow(_ context.Context, chainID uint64, from, to time.Time) (db.TicketWindow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketWindow"); err != nil {
		return db.TicketWindow{}, err
	}
	var out db.TicketWindow
	keep := func(v *sql.NullInt64, round uint64, better bool) {
		if !v.Valid || better {
			*v = sql.NullInt64{Int64: int64(round), Valid: true}
		}
	}
	for _, r := range m.tickets(chainID) {
		n := int64(r.Round)
		switch {
		case r.TS.Before(from):
			keep(&out.Before, r.Round, n > out.Before.Int64)
		case !r.TS.Before(to):
			keep(&out.After, r.Round, n < out.After.Int64)
		default:
			keep(&out.First, r.Round, n < out.First.Int64)
			keep(&out.Last, r.Round, n > out.Last.Int64)
		}
	}
	return out, nil
}

func (m *MemStore) TicketRounds(_ context.Context, chainID, from, to, roundMax uint64) ([]db.TicketRound, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketRounds"); err != nil {
		return nil, err
	}
	held := map[uint64]map[string]uint64{}
	rounds := map[uint64]*db.TicketRound{}
	for _, r := range m.tickets(chainID) {
		t := rounds[r.Round]
		if t == nil {
			t = &db.TicketRound{Round: r.Round, FirstSale: r.TS, Price: r.Price, Revenue: db.NewWei(nil), Wanted: sql.NullInt64{Valid: true}}
			rounds[r.Round], held[r.Round] = t, map[string]uint64{}
		}
		t.Tickets += r.Tickets
		t.Revenue.Add(t.Revenue.Int, paidFor(r))
		t.Wanted.Int64 += min(r.Wanted.Int64, int64(max(r.Tickets, roundMax)))
		t.Wanted.Valid = t.Wanted.Valid && r.Wanted.Valid
		held[r.Round][r.Buyer] += r.Tickets
	}
	out := []db.TicketRound{}
	for n, t := range rounds {
		if n < from || n >= to {
			continue
		}
		t.Buyers = uint64(len(held[n]))
		for buyer, tickets := range held[n] {
			t.Renewed += min(tickets, held[n-1][buyer])
		}
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Round < out[j].Round })
	return out, nil
}

func (m *MemStore) TicketBuyers(_ context.Context, chainID, from, to uint64, limit int) ([]db.TicketBuyer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketBuyers"); err != nil {
		return nil, err
	}
	buyers := map[string]*db.TicketBuyer{}
	rounds := map[string]map[uint64]bool{}
	for _, r := range m.tickets(chainID) {
		if r.Round < from || r.Round >= to {
			continue
		}
		b := buyers[r.Buyer]
		if b == nil {
			b = &db.TicketBuyer{Buyer: r.Buyer, Spent: db.NewWei(nil)}
			buyers[r.Buyer], rounds[r.Buyer] = b, map[uint64]bool{}
		}
		b.Tickets += r.Tickets
		b.Spent.Add(b.Spent.Int, paidFor(r))
		b.LastRound = max(b.LastRound, r.Round)
		rounds[r.Buyer][r.Round] = true
	}
	out := []db.TicketBuyer{}
	for buyer, b := range buyers {
		b.Rounds = uint64(len(rounds[buyer]))
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tickets != out[j].Tickets {
			return out[i].Tickets > out[j].Tickets
		}
		if c := out[i].Spent.Cmp(out[j].Spent.Int); c != 0 {
			return c > 0
		}
		return out[i].Buyer < out[j].Buyer
	})
	return out[:min(limit, len(out))], nil
}

func (m *MemStore) TicketBuyerTotals(_ context.Context, chainID, from, to uint64) (db.TicketBuyerTotals, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketBuyerTotals"); err != nil {
		return db.TicketBuyerTotals{}, err
	}
	before, buyers, keys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	out := db.TicketBuyerTotals{Keys: sql.NullInt64{Valid: true}}
	for _, r := range m.tickets(chainID) {
		if r.Round >= to {
			continue
		}
		if r.Round < from {
			before[r.Buyer] = true
			continue
		}
		buyers[r.Buyer], keys[r.KeyHash.String] = true, true
		out.Keys.Valid = out.Keys.Valid && r.KeyHash.Valid
	}
	for b := range buyers {
		if !before[b] {
			out.NewBuyers++
		}
	}
	out.Buyers = uint64(len(buyers))
	if out.Keys.Valid {
		out.Keys.Int64 = int64(len(keys))
	}
	return out, nil
}

func (m *MemStore) SeatCost(_ context.Context, chainID, from, to uint64) (db.SeatCost, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("SeatCost"); err != nil {
		return db.SeatCost{}, err
	}
	out, seen := db.SeatCost{Cost: db.NewWei(nil)}, map[uint64]bool{}
	for _, r := range m.tickets(chainID) {
		if r.Round < from || r.Round >= to || seen[r.Round] {
			continue
		}
		seen[r.Round] = true
		out.Rounds++
		out.Cost.Add(out.Cost.Int, r.Price.BigInt())
	}
	return out, nil
}

func (m *MemStore) TicketTimes(_ context.Context, chainID, from, to uint64) (map[uint64]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("TicketTimes"); err != nil {
		return nil, err
	}
	out := map[uint64]time.Time{}
	for _, r := range m.tickets(chainID) {
		if r.BlockNumber >= from && r.BlockNumber <= to {
			out[r.BlockNumber] = r.TS
		}
	}
	return out, nil
}

func (m *MemStore) IncompleteTicket(_ context.Context, chainID, from uint64) (block uint64, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail("IncompleteTicket"); err != nil {
		return 0, false, err
	}
	for _, r := range m.tickets(chainID) {
		if r.BlockNumber >= from && !r.Wanted.Valid && (!ok || r.BlockNumber < block) {
			block, ok = r.BlockNumber, true
		}
	}
	return block, ok, nil
}
