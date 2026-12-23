package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/tirante-dev/gascurve/internal/db"
	"github.com/tirante-dev/gascurve/internal/db/dbtest"
	"github.com/tirante-dev/gascurve/internal/model"
)

// feedStore holds a one-hour sale whose round `current` ends an hour after start.
func feedStore(t *testing.T, current uint64, end time.Time) *dbtest.MemStore {
	t.Helper()
	s := historyStore(t)
	setFeed(t, s, model.FastFeed{Token: "WETH", Decimals: 18, Round: current, RoundSeconds: 3600, RoundMax: 200, RoundEndAt: end.Format(time.RFC3339), Totals: &model.FastFeedTotals{}})
	return s
}

func setFeed(t *testing.T, s *dbtest.MemStore, feed model.FastFeed) {
	t.Helper()
	raw, err := json.Marshal(model.LiveActivity{FastFeed: &feed})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(context.Background(), historyChain, db.StateLiveActivity, string(raw)); err != nil {
		t.Fatal(err)
	}
}

func fastFeed(t *testing.T, s *dbtest.MemStore, query string) (model.FastFeedSeries, reply) {
	t.Helper()
	resp, body := get(t, newServer(t, s), "/api/v1/networks/pga/fast-feed"+query)
	var out model.FastFeedSeries
	if resp.StatusCode == 200 {
		decode(t, body, &out)
	}
	return out, resp
}

func TestFastFeedHistory(t *testing.T) {
	end := now.Truncate(time.Hour).Add(time.Hour)
	s := feedStore(t, 100, end)
	sale := func(block, round uint64, buyer string, price int64, tickets uint64) db.TicketPurchase {
		at := end.Add(-time.Duration(101-round)*time.Hour + time.Minute)
		return db.TicketPurchase{ChainID: historyChain, BlockNumber: block, TS: at, Buyer: buyer, Round: round, Price: db.NewWei(big.NewInt(price)), Tickets: tickets,
			Wanted: sql.NullInt64{Int64: int64(tickets) + 1, Valid: true}, KeyHash: sql.NullString{String: buyer, Valid: true}}
	}
	if err := s.InsertTicketPurchases(context.Background(), []db.TicketPurchase{
		sale(1, 50, "0xa", 5, 1), sale(2, 97, "0xa", 10, 3), sale(3, 98, "0xa", 20, 2), sale(4, 98, "0xb", 20, 1), sale(5, 100, "0xb", 30, 1),
	}); err != nil {
		t.Fatal(err)
	}

	// An hour holds one or two rounds, so the history reaches back to 24 of them.
	out, _ := fastFeed(t, s, "?range=1h")
	h := out.FastFeed
	if h == nil || !h.Extended || h.FirstRound != 77 || h.LastRound != 100 || len(h.Points) != 24 || h.Total.Rounds != 24 {
		t.Fatalf("extended history: %+v", h)
	}
	if p := h.Points[21]; p.Round != 98 || p.T != end.Add(-3*time.Hour).Unix() || p.Tickets != 3 || p.Buyers != 2 || p.Renewed != 2 || *p.PriceMin != "20" || *p.PriceMax != "20" || p.Revenue != "60" {
		t.Fatalf("round 98: %+v", p)
	}
	if p := h.Points[22]; p.Round != 99 || p.T != end.Add(-2*time.Hour).Unix() || p.Tickets != 0 || p.PriceMin != nil || p.Revenue != "0" {
		t.Fatalf("a round without a sale: %+v", p)
	}
	if tot := h.Total; tot.Tickets != 7 || tot.Revenue != "120" || tot.Renewed != 2 || tot.Buyers != 2 || tot.NewBuyers != 1 || *tot.Wanted != 11 || *tot.Keys != 2 {
		t.Fatalf("totals: %+v", tot)
	}
	if len(h.TopBuyers) != 2 || h.TopBuyers[0].Address != "0xa" || h.TopBuyers[0].Tickets != 5 || h.TopBuyers[0].Rounds != 2 {
		t.Fatalf("top buyers: %+v", h.TopBuyers)
	}
	if len(h.Recent) != 5 || h.Recent[0].Round != 100 {
		t.Fatalf("recent: %+v", h.Recent)
	}
	// The round in progress is not part of what a seat has cost, and a week is longer than 100 rounds.
	if c := h.SeatCosts; len(c) != 1 || c[0].Rounds != 24 || c[0].Priced != 2 || c[0].Cost != "30" {
		t.Fatalf("seat costs: %+v", c)
	}

	if out, _ := fastFeed(t, s, "?range=all"); out.FastFeed.FirstRound != 50 || out.FastFeed.Extended {
		t.Fatalf("all: %+v", out.FastFeed)
	}
	// A sale of the next round can be stored before the round is read.
	if err := s.InsertTicketPurchases(context.Background(), []db.TicketPurchase{sale(6, 101, "0xc", 30, 1)}); err != nil {
		t.Fatal(err)
	}
	h = func() *model.FastFeedHistory { out, _ := fastFeed(t, s, "?range=24h"); return out.FastFeed }()
	if p := h.Points[len(h.Points)-1]; h.LastRound != 101 || p.Round != 101 || p.T != end.Unix() || p.Tickets != 1 || h.Points[len(h.Points)-2].T != end.Add(-time.Hour).Unix() {
		t.Fatalf("a sale ahead of the round: %+v", h)
	}
	for rng, want := range map[string]string{"24h": cacheHour, "7d": cacheHour, "90d": cacheRounds, "all": cacheRounds} {
		if _, resp := fastFeed(t, s, "?range="+rng); resp.Header.Get("Cache-Control") != want {
			t.Errorf("%s: cached %q", rng, resp.Header.Get("Cache-Control"))
		}
	}
	if _, resp := fastFeed(t, s, "?range=2h"); resp.StatusCode != 400 {
		t.Fatalf("a range that is not served: %d", resp.StatusCode)
	}
}

func TestFastFeedHistoryUnavailable(t *testing.T) {
	end := now.Add(time.Hour)
	if out, _ := fastFeed(t, historyStore(t), ""); out.FastFeed != nil || out.Range != "24h" {
		t.Fatalf("a chain without a sale: %+v", out)
	}
	s := feedStore(t, 50, end)
	if out, _ := fastFeed(t, s, ""); out.FastFeed == nil || len(out.FastFeed.Points) != 1 || out.FastFeed.Total.Tickets != 0 {
		t.Fatalf("no sale yet: %+v", out.FastFeed)
	}
	for _, method := range []string{"GetState", "TicketSpan", "TicketRounds", "TicketBuyerTotals", "TicketBuyers", "SeatCost", "RecentTickets"} {
		s.SetFailure(method, true)
		if _, resp := fastFeed(t, s, ""); resp.StatusCode != 500 {
			t.Errorf("%s failing answered %d", method, resp.StatusCode)
		}
		s.SetFailure(method, false)
	}
	setFeed(t, s, model.FastFeed{Round: 5, RoundSeconds: 3600, RoundEndAt: "soon", Totals: &model.FastFeedTotals{}})
	if _, resp := fastFeed(t, s, ""); resp.StatusCode != 500 {
		t.Fatalf("an unreadable round end answered %d", resp.StatusCode)
	}
	if out, resp := fastFeed(t, dbtest.New(), ""); resp.StatusCode != 404 {
		t.Fatalf("unknown network: %d %+v", resp.StatusCode, out)
	}
}

func TestRoundPointsFold(t *testing.T) {
	const hour = int64(3600)
	rounds := []db.TicketRound{}
	for n := uint64(1); n <= 1500; n++ {
		rounds = append(rounds, db.TicketRound{Round: n, FirstSale: time.Unix(int64(n)*hour+5, 0), Price: db.WeiFromUint64(n), Revenue: db.WeiFromUint64(1), Tickets: 2, Buyers: 1})
	}
	got := roundPoints(rounds, 1, 1500, 1500*hour, hour)
	if len(got) != 500 {
		t.Fatalf("%d points", len(got))
	}
	if p := got[1]; p.Round != 4 || p.Rounds != 3 || p.T != 4*hour || p.Tickets != 6 || *p.PriceMin != "4" || *p.PriceMax != "6" || p.Revenue != "3" {
		t.Fatalf("folded point: %+v", p)
	}
}

func TestRoundSpan(t *testing.T) {
	at := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	const hour, week = uint64(3600), 7 * 24 * time.Hour
	for name, c := range map[string]struct {
		span       db.TicketSpan
		current    uint64
		duration   time.Duration
		from, last uint64
		extended   bool
	}{
		"no sale ever":              {db.TicketSpan{}, 9, week, 9, 9, false},
		"no sale in the range":      {db.TicketSpan{First: at(100), Last: at(500)}, 740, week, 573, 740, false},
		"a quiet start":             {db.TicketSpan{First: at(100), Last: at(740), Since: at(700)}, 740, week, 573, 740, false},
		"younger than the range":    {db.TicketSpan{First: at(700), Last: at(740), Since: at(700)}, 740, week, 700, 740, false},
		"a day of hours is no more": {db.TicketSpan{First: at(100), Last: at(739), Since: at(718)}, 740, 24 * time.Hour, 717, 740, false},
		"an hour reaches further":   {db.TicketSpan{First: at(100), Last: at(740), Since: at(740)}, 740, time.Hour, 717, 740, true},
		"as far as there is":        {db.TicketSpan{First: at(735), Last: at(740), Since: at(740)}, 740, time.Hour, 735, 740, true},
		"shorter rounds before":     {db.TicketSpan{First: at(1), Last: at(740), Since: at(300)}, 740, week, 300, 740, false},
		"everything":                {db.TicketSpan{First: at(100), Last: at(741), Since: at(100)}, 740, 0, 100, 741, false},
	} {
		if from, last, extended := roundSpan(c.span, c.current, c.duration, hour); from != c.from || last != c.last || extended != c.extended {
			t.Errorf("%s: rounds %d to %d, extended %t", name, from, last, extended)
		}
	}
}

// Hour-long rounds followed by day-long ones share a day boundary, and must still be laid out in order.
func TestRoundPointsStayInOrder(t *testing.T) {
	const day = int64(86_400)
	row := func(n uint64, at int64) db.TicketRound {
		return db.TicketRound{Round: n, FirstSale: time.Unix(at, 0), Price: db.WeiFromUint64(1), Revenue: db.WeiFromUint64(1), Tickets: 1}
	}
	got := roundPoints([]db.TicketRound{row(1, 10*day+3600), row(2, 10*day+7200), row(4, 11*day+5)}, 1, 6, 13*day, day)
	for i := 1; i < len(got); i++ {
		if got[i].T <= got[i-1].T {
			t.Fatalf("round %d at %d, round %d at %d", got[i-1].Round, got[i-1].T, got[i].Round, got[i].T)
		}
	}
}

func TestFastFeedWindow(t *testing.T) {
	end := now.Truncate(time.Hour).Add(time.Hour)
	s := feedStore(t, 100, end)
	at := func(round uint64) time.Time { return end.Add(-time.Duration(101-round) * time.Hour) }
	sale := func(block, round uint64, buyer string, tickets uint64) db.TicketPurchase {
		return db.TicketPurchase{ChainID: historyChain, BlockNumber: block, TS: at(round).Add(time.Minute), Buyer: buyer, Round: round, Price: db.WeiFromUint64(10), Tickets: tickets}
	}
	if err := s.InsertTicketPurchases(context.Background(), []db.TicketPurchase{sale(1, 90, "0xa", 3), sale(2, 91, "0xa", 2), sale(3, 93, "0xb", 4), sale(4, 95, "0xc", 9)}); err != nil {
		t.Fatal(err)
	}
	query := func(from, to time.Time) string { return fmt.Sprintf("?from=%d&to=%d", from.Unix(), to.Unix()) }

	// From inside round 91 to inside round 93: three whole rounds, and nothing sold before or after them.
	out, resp := fastFeed(t, s, query(at(91).Add(30*time.Minute), at(93).Add(10*time.Minute)))
	h := out.FastFeed
	if out.Range != "custom" || h.Extended || h.FirstRound != 91 || h.LastRound != 93 || len(h.Points) != 3 || h.Points[0].T != at(91).Unix() || h.Points[2].T != at(93).Unix() {
		t.Fatalf("rounds touched: %s %+v", out.Range, h)
	}
	if tot := h.Total; tot.Rounds != 3 || tot.Tickets != 6 || tot.Revenue != "60" || tot.Renewed != 2 || tot.Buyers != 2 || tot.NewBuyers != 1 {
		t.Fatalf("totals: %+v", tot)
	}
	if len(h.TopBuyers) != 2 || h.TopBuyers[0].Address != "0xb" {
		t.Fatalf("top buyers: %+v", h.TopBuyers)
	}
	if got := resp.Header.Get("Cache-Control"); got != cacheRounds {
		t.Errorf("a settled window: cached %q", got)
	}
	// A window with an edge on a round's start does not take in the round that starts there.
	if out, _ := fastFeed(t, s, query(at(92), at(93))); out.FastFeed.FirstRound != 92 || out.FastFeed.LastRound != 92 || out.FastFeed.Total.Tickets != 0 {
		t.Fatalf("one quiet round: %+v", out.FastFeed)
	}
	out, resp = fastFeed(t, s, query(at(100), now.Add(time.Hour)))
	if out.FastFeed.FirstRound != 100 || out.FastFeed.LastRound != 100 || resp.Header.Get("Cache-Control") != cacheHour {
		t.Fatalf("the round in progress: %+v %q", out.FastFeed, resp.Header.Get("Cache-Control"))
	}
	if _, resp := fastFeed(t, s, "?from=10"); resp.StatusCode != 400 {
		t.Fatalf("half a window answered %d", resp.StatusCode)
	}
	s.SetFailure("TicketWindow", true)
	if _, resp := fastFeed(t, s, query(at(92), at(93))); resp.StatusCode != 500 {
		t.Fatalf("a failing store answered %d", resp.StatusCode)
	}
}

// Rounds were a day long until 20 and are an hour long since, so counting hours back overshoots.
func TestWindowRoundsAcrossALengthChange(t *testing.T) {
	const hour = int64(3600)
	at := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	end := time.Unix(1000*hour, 0)
	win := timeWindow{from: time.Unix(700*hour, 0), to: time.Unix(760*hour, 0)}
	for name, c := range map[string]struct {
		sold       db.TicketWindow
		from, last uint64
	}{
		"sales inside":          {db.TicketWindow{Before: at(12), First: at(13), Last: at(15), After: at(16)}, 12, 15}, // 12 may still have been selling
		"sales only around it":  {db.TicketWindow{Before: at(12), After: at(16)}, 12, 12},
		"no sale at all":        {db.TicketWindow{}, 0, 0},
		"nothing sold since it": {db.TicketWindow{Before: at(12)}, 12, 12},
	} {
		if from, last := windowRounds(c.sold, win, 100, end, hour); from != c.from || last != c.last {
			t.Errorf("%s: rounds %d to %d", name, from, last)
		}
	}
	// A round sold before the clock was read ends after the one it calls current.
	if from, last := windowRounds(db.TicketWindow{First: at(100), Last: at(101)}, timeWindow{from: end.Add(-time.Minute), to: end.Add(time.Minute)}, 100, end, hour); from != 100 || last != 101 {
		t.Errorf("past the round read: %d to %d", from, last)
	}
}
