package nitro

import (
	"context"
	"fmt"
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
}

// DecodeTicketPurchase decodes a TicketsPurchased log.
func DecodeTicketPurchase(l Log) (*TicketPurchase, error) {
	if len(l.Topics) != 4 || l.Topics[0] != ticketsPurchasedTopic {
		return nil, fmt.Errorf("log %s/%d: not a TicketsPurchased event", l.TxHash, l.LogIndex)
	}
	p := &TicketPurchase{Contract: l.Address, BlockNumber: l.BlockNumber, Timestamp: l.BlockTimestamp, TxHash: l.TxHash, LogIndex: l.LogIndex}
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
}

// FastFeedRound reads the round in progress from a ticket contract.
func (c *Client) FastFeedRound(ctx context.Context, contract string) (*FastFeedRound, error) {
	out := &FastFeedRound{}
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
	}
	reqs := make([]Request, 0, len(fields)+1)
	reqs = append(reqs, SelectorCall(contract, SigCurrentPrice))
	for _, field := range fields {
		reqs = append(reqs, SelectorCall(contract, field.sig))
	}
	results, err := c.chunk(ctx, reqs)
	if err != nil {
		return nil, err
	}
	data, err := callBytes(results[0])
	if err == nil {
		out.Price, err = wordBig(data, 0)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", SigCurrentPrice, err)
	}
	for i, field := range fields {
		data, err := callBytes(results[i+1])
		if err == nil {
			*field.dst, err = wordUint64(data, 0)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field.sig, err)
		}
	}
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
