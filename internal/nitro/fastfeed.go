package nitro

import (
	"context"
	"fmt"
	"math"
	"math/big"
)

// Fast Feed is the sequencer's paid transaction feed. A ticket contract sells access to it in rounds,
// at a price that moves from round to round.
const (
	SigTicketsPurchased      = "TicketsPurchased(address,uint256,bytes32,uint256,uint256,uint256)"
	SigRoundNumber           = "roundNumber()"
	SigCurrentPrice          = "currentPrice()"
	SigRoundEnd              = "roundEnd()"
	SigRoundDuration         = "roundDuration()"
	SigTicketsSoldThisRound  = "ticketsSoldThisRound()"
	SigTargetTicketsPerRound = "targetTicketsPerRound()"
	SigMaxTicketsPerRound    = "maxTicketsPerRound()"
	SigExcessTicketsSold     = "excessTicketsSold()"
	SigMinimumPrice          = "minimumPrice()"
	SigPriceUpdateFraction   = "priceUpdateFraction()"
	SigGrandfatherPeriodEnd  = "grandfatherPeriodEnd()"
	SigIsAdminUpdateQueued   = "isAdminUpdateQueued()"
)

// FastFeedContract is a chain's ticket contract. FirstBlock is at or before its first event.
type FastFeedContract struct {
	Address    string
	Token      string
	Decimals   int
	FirstBlock uint64
}

// FastFeedContracts are the deployments by chain id, read from the chains themselves.
var FastFeedContracts = map[uint64]FastFeedContract{
	4663:   {Address: "0x4f3de96fc38e98df5ebfa626b0eae67a4b491655", Token: "WETH", Decimals: 18, FirstBlock: 139_236_172},
	46630:  {Address: "0x052641aa2438171fd9a662575ef920229afd1972", Token: "WETH", Decimals: 18, FirstBlock: 166_063_272},
	42161:  {Address: "0x451dd62c26b753d07d6104aac6865aae73a6a598", Token: "USDG", Decimals: 6, FirstBlock: 508_142_544},
	421614: {Address: "0x6f940179448e0a1c7bd8cfcb787555eb85cfc879", Token: "TEST", Decimals: 6, FirstBlock: 307_000_000},
}

var ticketsPurchasedTopic = EventTopic(SigTicketsPurchased)

// TicketPurchase is a decoded TicketsPurchased event. Price is per ticket, in the contract's token.
type TicketPurchase struct {
	Contract    string
	BlockNumber uint64
	Timestamp   uint64
	TxHash      string
	LogIndex    uint64
	Buyer       string
	Round       uint64
	Price       *big.Int
	Tickets     uint64
	// Wanted is what the buyer asked for: the contract fills an order only up to the round's cap.
	Wanted  uint64
	KeyHash string
}

// DecodeTicketPurchase decodes a TicketsPurchased log.
func DecodeTicketPurchase(l Log) (*TicketPurchase, error) {
	if len(l.Topics) != 4 || l.Topics[0] != ticketsPurchasedTopic {
		return nil, fmt.Errorf("log %s/%d: not a TicketsPurchased event", l.TxHash, l.LogIndex)
	}
	p := &TicketPurchase{Contract: l.Address, BlockNumber: l.BlockNumber, Timestamp: l.BlockTimestamp, TxHash: l.TxHash, LogIndex: l.LogIndex, KeyHash: l.Topics[3]}
	var err error
	if p.Buyer, err = wordAddress(mustDecode(l.Topics[1]), 0); err != nil {
		return nil, fmt.Errorf("log %s/%d buyer: %w", l.TxHash, l.LogIndex, err)
	}
	if p.Round, err = wordUint64(mustDecode(l.Topics[2]), 0); err != nil {
		return nil, fmt.Errorf("log %s/%d round: %w", l.TxHash, l.LogIndex, err)
	}
	if p.Price, err = wordBig(l.Data, 0); err != nil {
		return nil, fmt.Errorf("log %s/%d price: %w", l.TxHash, l.LogIndex, err)
	}
	if p.Tickets, err = wordUint64(l.Data, 1); err != nil {
		return nil, fmt.Errorf("log %s/%d tickets: %w", l.TxHash, l.LogIndex, err)
	}
	wanted, err := wordBig(l.Data, 2)
	if err != nil {
		return nil, fmt.Errorf("log %s/%d tickets wanted: %w", l.TxHash, l.LogIndex, err)
	}
	// The buyer chooses this number, and the largest uint256 is a natural way to ask for all there are.
	p.Wanted = math.MaxUint64
	if wanted.IsUint64() {
		p.Wanted = wanted.Uint64()
	}
	return p, nil
}

// TicketLogs fetches a Fast Feed contract's purchase events over [from, to].
func (c *Client) TicketLogs(ctx context.Context, contract string, from, to uint64) ([]Log, error) {
	return c.Logs(ctx, from, to, contract, []string{ticketsPurchasedTopic})
}

// FastFeedRound is the ticket round in progress.
type FastFeedRound struct {
	Number   uint64
	Price    *big.Int
	End      uint64
	Duration uint64
	Sold     uint64
	Target   uint64
	Max      uint64
	// Excess is the tickets sold above target by earlier rounds, which sets this round's price.
	Excess         uint64
	MinPrice       *big.Int
	UpdateFraction uint64
	// HoldersEnd is when anyone may buy: until then only the previous round's holders can.
	HoldersEnd uint64
	// Queued says the owner has changed the sale's parameters from the next round on.
	Queued bool
}

// maxTicketPrice is the contract's cap, the largest uint72.
var maxTicketPrice = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 72), big.NewInt(1))

// NextPrice is what the next round charges if this one ends with sold tickets, by the contract's own
// EIP-4844 rule. It is nil while a parameter change is queued, whose effect is not known here.
func (r *FastFeedRound) NextPrice(sold uint64) *big.Int {
	if r.Queued || r.UpdateFraction == 0 || r.MinPrice == nil {
		return nil
	}
	excess := uint64(0)
	if total := r.Excess + sold; total > r.Target {
		excess = total - r.Target
	}
	return fakeExponential(r.MinPrice, excess, r.UpdateFraction)
}

// fakeExponential is EIP-4844's integer approximation of factor * e^(num/den), capped at maxTicketPrice.
func fakeExponential(factor *big.Int, num, den uint64) *big.Int {
	n, d := new(big.Int).SetUint64(num), new(big.Int).SetUint64(den)
	limit := new(big.Int).Mul(maxTicketPrice, d)
	sum, term := new(big.Int), new(big.Int).Mul(factor, d)
	for i := int64(1); term.Sign() > 0; i++ {
		sum.Add(sum, term)
		if sum.Cmp(limit) >= 0 {
			return new(big.Int).Set(maxTicketPrice)
		}
		term.Mul(term, n)
		term.Div(term, new(big.Int).Mul(d, big.NewInt(i)))
	}
	return sum.Div(sum, d)
}

// FastFeedRound reads the round in progress at a block from a ticket contract. The block is pinned because
// a paced endpoint splits the calls, and a round ending between them would mix two rounds.
func (c *Client) FastFeedRound(ctx context.Context, contract string, block uint64) (*FastFeedRound, error) {
	out := &FastFeedRound{}
	var queued uint64
	fields := []struct {
		sig string
		dst *uint64
	}{
		{SigRoundNumber, &out.Number},
		{SigRoundEnd, &out.End},
		{SigRoundDuration, &out.Duration},
		{SigTicketsSoldThisRound, &out.Sold},
		{SigTargetTicketsPerRound, &out.Target},
		{SigMaxTicketsPerRound, &out.Max},
		{SigExcessTicketsSold, &out.Excess},
		{SigPriceUpdateFraction, &out.UpdateFraction},
		{SigGrandfatherPeriodEnd, &out.HoldersEnd},
		{SigIsAdminUpdateQueued, &queued},
	}
	prices := []struct {
		sig string
		dst **big.Int
	}{
		{SigCurrentPrice, &out.Price},
		{SigMinimumPrice, &out.MinPrice},
	}
	tag := blockTag(block)
	reqs := make([]Request, 0, len(fields)+len(prices))
	for _, price := range prices {
		reqs = append(reqs, SelectorCallAt(contract, price.sig, tag))
	}
	for _, field := range fields {
		reqs = append(reqs, SelectorCallAt(contract, field.sig, tag))
	}
	results, err := c.chunk(ctx, reqs)
	if err != nil {
		return nil, err
	}
	for i, price := range prices {
		data, err := callBytes(results[i])
		if err == nil {
			*price.dst, err = wordBig(data, 0)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", price.sig, err)
		}
	}
	for i, field := range fields {
		data, err := callBytes(results[len(prices)+i])
		if err == nil {
			*field.dst, err = wordUint64(data, 0)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field.sig, err)
		}
	}
	out.Queued = queued != 0
	return out, nil
}

// CollectsTips reports whether the chain charges priority fees. A chain whose ArbOS predates the
// setting reverts the getter, and collects none.
func (c *Client) CollectsTips(ctx context.Context) (bool, error) {
	sel := Selector(SigGetCollectTips)
	data, err := c.CallContract(ctx, ArbOwnerPublicAddress, sel[:])
	if IsRevert(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", SigGetCollectTips, err)
	}
	return wordBool(data, 0)
}
