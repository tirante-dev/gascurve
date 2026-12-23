package nitro

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tirante-dev/gascurve/internal/config"
)

const (
	sender = "0x00000000000000000000000000000000000000a1"
	pool   = "0x00000000000000000000000000000000000000b2"
)

func word64(v uint64) string { return fmt.Sprintf("%064x", v) }

func receiptOf(kind, to, status, price string, logs ...rawLog) rawReceipt {
	gas, poster := "0x64", "0xa"
	return rawReceipt{Type: kind, Status: status, From: sender, To: to, EffectiveGasPrice: price, GasUsed: &gas, GasUsedForL1: &poster, Logs: logs}
}

func TestReceiptActivity(t *testing.T) {
	base := big.NewInt(20)
	got := receiptActivity([]rawReceipt{
		receiptOf("0x6a", pool, "0x1", "0x0"),                                          // ArbOS internal: not a transaction anyone sent
		receiptOf("0x2", pool, "0x1", "0x19", rawLog{Topics: []string{swapTopics[1]}}), // tips 5 on 90 compute gas
		receiptOf("0x0", pool, "0x0", "0x16"),                                          // a legacy price above the base fee is a tip too
		receiptOf("0x2", "", "0x1", "0x14"),
		receiptOf("0x68", pool, "0x1", "0x64"), // a retry runs at its own price and cannot tip
	}, base)
	if got == nil || got.Txs != 4 || got.Tipped != 2 || got.Failed != 1 || got.Creates != 1 || got.TipMax != 5 {
		t.Fatalf("activity: %+v", got)
	}
	if got.TipWei.Int64() != 450+180 || got.SwapTipWei.Int64() != 450 || got.FailedTipWei.Int64() != 180 {
		t.Fatalf("tips: %s %s %s", got.TipWei, got.SwapTipWei, got.FailedTipWei)
	}
	if got.FeeWei.Int64() != 2500+2200+2000+2000 {
		t.Fatalf("fees: %s", got.FeeWei)
	}
	if empty := receiptActivity(nil, base); empty == nil || empty.Txs != 0 {
		t.Fatalf("a block without receipts is known to be empty: %+v", empty)
	}
	good := receiptOf("0x2", pool, "0x1", "0x19")
	for name, change := range map[string]func(*rawReceipt){
		"type": func(r *rawReceipt) { r.Type = "" }, "status": func(r *rawReceipt) { r.Status = "" }, "price": func(r *rawReceipt) { r.EffectiveGasPrice = "" },
		"from": func(r *rawReceipt) { r.From = "0x12" }, "to": func(r *rawReceipt) { r.To = "zz" }, "gas": func(r *rawReceipt) { r.GasUsed = nil },
	} {
		bad := good
		change(&bad)
		if got := receiptActivity([]rawReceipt{good, bad}, base); got != nil {
			t.Errorf("a receipt without a usable %s left the block known: %+v", name, got)
		}
	}
	if receiptActivity([]rawReceipt{good}, nil) != nil || receiptActivity([]rawReceipt{good}, new(big.Int).Lsh(base, 80)) != nil {
		t.Error("activity without a usable base fee")
	}
}

func ticketLog() rawLog {
	return rawLog{
		Address: pool, BlockNumber: "0x10", TxHash: "0xabc", TxIndex: "0x1", LogIndex: "0x2",
		Topics: []string{ticketsPurchasedTopic, "0x" + strings.Repeat("0", 24) + sender[2:], "0x" + word64(7), "0x" + word64(1)},
		Data:   "0x" + word64(700) + word64(3) + word64(5),
	}
}

func TestTicketPurchases(t *testing.T) {
	if ticketsPurchasedTopic != "0xceaf54bf42f8c7a19d411dddc261c173306656d278197351855ec86be3ff307a" {
		t.Fatalf("topic %s is not the one the deployed contracts emit", ticketsPurchasedTopic)
	}
	short, badData, badIndex := ticketLog(), ticketLog(), ticketLog()
	noWanted := ticketLog()
	noWanted.Data = "0x" + word64(700) + word64(3)
	short.Topics, badData.Data, badIndex.LogIndex = short.Topics[:2], "0x"+word64(1), ""
	everything := ticketLog()
	everything.Data = "0x" + word64(700) + word64(3) + strings.Repeat("f", 64)
	if all := receiptTickets([]rawReceipt{receiptOf("0x2", pool, "0x1", "0x1", everything)}); len(all) != 1 || all[0].Wanted != math.MaxUint64 {
		t.Fatalf("an order for every ticket: %+v", all)
	}
	got := receiptTickets([]rawReceipt{receiptOf("0x2", pool, "0x1", "0x1", rawLog{}, rawLog{Topics: []string{"0x1"}}, short, badData, badIndex, noWanted, ticketLog())})
	if len(got) != 1 {
		t.Fatalf("purchases: %+v", got)
	}
	if p := got[0]; p.Buyer != sender || p.Round != 7 || p.Price.Int64() != 700 || p.Tickets != 3 || p.Contract != pool || p.BlockNumber != 16 || p.LogIndex != 2 || p.Wanted != 5 || p.KeyHash != "0x"+word64(1) {
		t.Fatalf("purchase: %+v", p)
	}
}

func TestCollectTipsAndFastFeedCalls(t *testing.T) {
	answers := map[string]string{}
	for i, sig := range []string{SigCurrentPrice, SigRoundNumber, SigRoundEnd, SigRoundDuration, SigTicketsSoldThisRound, SigTargetTicketsPerRound, SigMaxTicketsPerRound,
		SigExcessTicketsSold, SigPriceUpdateFraction, SigGrandfatherPeriodEnd, SigIsAdminUpdateQueued, SigMinimumPrice} {
		answers[SelectorHex(sig)] = word64(uint64(i + 1))
	}
	answers[SelectorHex(SigGetCollectTips)] = word64(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		type request struct {
			ID     int               `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		answer := func(q request) map[string]any {
			if q.Method == "eth_chainId" {
				return map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": "0x1237"}
			}
			var call struct {
				Data  string `json:"data"`
				Input string `json:"input"`
			}
			_ = json.Unmarshal(q.Params[0], &call)
			out := map[string]any{"jsonrpc": "2.0", "id": q.ID}
			if v, ok := answers[call.Data+call.Input]; ok {
				out["result"] = "0x" + v
			} else {
				out["error"] = map[string]any{"code": 3, "message": "execution reverted"}
			}
			return out
		}
		var batch []request
		if json.Unmarshal(raw, &batch) == nil {
			out := make([]any, len(batch))
			for i, q := range batch {
				out[i] = answer(q)
			}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		var one request
		_ = json.Unmarshal(raw, &one)
		_ = json.NewEncoder(w).Encode(answer(one))
	}))
	defer srv.Close()
	p := NewPool(PoolConfig{ChainID: 4663, BatchSize: 10, Endpoints: []config.EndpointConfig{{RPCURL: srv.URL}}})
	ctx := context.Background()

	if on, err := p.CollectsTips(ctx); err != nil || !on {
		t.Fatalf("collects tips: %v %v", on, err)
	}
	got, err := p.FastFeedRound(ctx, pool, 16)
	if err != nil || got.Price.Int64() != 1 || got.MinPrice.Int64() != 12 {
		t.Fatalf("round: %+v %v", got, err)
	}
	got.Price, got.MinPrice = nil, nil
	if *got != (FastFeedRound{Number: 2, End: 3, Duration: 4, Sold: 5, Target: 6, Max: 7, Excess: 8, UpdateFraction: 9, HoldersEnd: 10, Queued: true}) {
		t.Fatalf("round: %+v", got)
	}
	delete(answers, SelectorHex(SigRoundEnd))
	if _, err := p.FastFeedRound(ctx, pool, 16); err == nil {
		t.Fatal("a round missing a field was accepted")
	}
	delete(answers, SelectorHex(SigCurrentPrice))
	if _, err := p.FastFeedRound(ctx, pool, 16); err == nil {
		t.Fatal("a round missing its price was accepted")
	}
	delete(answers, SelectorHex(SigGetCollectTips))
	if on, err := p.CollectsTips(ctx); err != nil || on {
		t.Fatalf("a chain without the getter: %v %v", on, err)
	}
}

// The prices are ones the deployed contracts charged: Robinhood Chain rounds 1548 to 1558.
func TestFastFeedNextPrice(t *testing.T) {
	round := func(excess uint64) *FastFeedRound {
		return &FastFeedRound{Excess: excess, Target: 25, Max: 200, UpdateFraction: 84, MinPrice: big.NewInt(700_000_000_000_000)}
	}
	for _, c := range []struct {
		excess, sold uint64
		want         string
	}{
		{99, 25, "2274809891266347"},
		{99, 0, "1689237826571008"},
		{10, 15, "700000000000000"},
		{10, 0, "700000000000000"},
		{1 << 40, 200, maxTicketPrice.String()},
	} {
		if got := round(c.excess).NextPrice(c.sold); got.String() != c.want {
			t.Errorf("excess %d, %d sold: next price %s, want %s", c.excess, c.sold, got, c.want)
		}
	}
	queued, unread, noMinimum := round(99), round(99), round(99)
	queued.Queued, unread.UpdateFraction, noMinimum.MinPrice = true, 0, nil
	for name, r := range map[string]*FastFeedRound{"queued change": queued, "no fraction": unread, "no minimum": noMinimum} {
		if got := r.NextPrice(25); got != nil {
			t.Errorf("%s: forecast %s", name, got)
		}
	}
}

func TestDecodeSetCollectTips(t *testing.T) {
	call := func(v uint64) []byte {
		sel := Selector(SigSetCollectTips)
		return append(sel[:], encodeUint64(v)...)
	}
	if EncodeHex(call(1)[:4]) != "0xa858dbe2" {
		t.Fatal("the selector is not the one migration 9 rewrites")
	}
	for v, want := range map[uint64]bool{0: false, 1: true} {
		method, args, _, _, err := DecodeOwnerCalldata(call(v))
		if err != nil || method != "setCollectTips" || args["collectTips"] != want {
			t.Fatalf("setCollectTips(%d): %s %v %v", v, method, args, err)
		}
	}
	if _, _, _, _, err := DecodeOwnerCalldata(call(2)); err == nil {
		t.Fatal("2 is not a bool")
	}
}
