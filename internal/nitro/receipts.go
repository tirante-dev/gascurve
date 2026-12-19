package nitro

import (
	"math/big"
	"slices"

	"github.com/tirante-dev/gascurve/internal/activity"
)

// First type of the transactions ArbOS defines itself. Those below it are signed by users and can tip.
const firstArbitrumTxType = 0x64

// swapTopics are the Swap events of the Uniswap v2, v3 and v4 pools, which forks emit unchanged.
var swapTopics = []string{
	EventTopic("Swap(address,uint256,uint256,uint256,uint256,address)"),
	EventTopic("Swap(address,address,int256,int256,uint160,uint128,int24)"),
	EventTopic("Swap(bytes32,address,int128,int128,uint160,uint128,int24,uint24)"),
}

// receiptActivity aggregates validated receipts, nil when any lacks a field the aggregate needs: a
// record over some of the transactions would read as one over all of them.
func receiptActivity(receipts []rawReceipt, baseFee *big.Int) *activity.Record {
	if baseFee == nil || !baseFee.IsUint64() {
		return nil
	}
	out := activity.New()
	for _, r := range receipts {
		kind, err := HexUint64(r.Type)
		if err != nil {
			return nil
		}
		if kind == InternalTxType {
			continue
		}
		tx, ok := receiptTx(r, baseFee.Uint64())
		if !ok {
			return nil
		}
		if kind >= firstArbitrumTxType {
			tx.GasPrice = min(tx.GasPrice, tx.BaseFee)
		}
		out.Add(tx)
	}
	return out
}

func receiptTx(r rawReceipt, baseFee uint64) (activity.Tx, bool) {
	tx := activity.Tx{Create: r.To == "", Failed: r.Status == "0x0", BaseFee: baseFee}
	if r.Status == "" || r.GasUsed == nil || r.GasUsedForL1 == nil {
		return tx, false
	}
	var errs [4]error
	tx.GasUsed, errs[0] = HexUint64(*r.GasUsed)
	tx.PosterGas, errs[1] = HexUint64(*r.GasUsedForL1)
	tx.GasPrice, errs[2] = HexUint64(r.EffectiveGasPrice)
	tx.From, errs[3] = addressOf(r.From)
	for _, err := range errs {
		if err != nil {
			return tx, false
		}
	}
	if !tx.Create {
		to, err := addressOf(r.To)
		if err != nil {
			return tx, false
		}
		tx.To = to
	}
	tx.Swap = slices.ContainsFunc(r.Logs, func(l rawLog) bool {
		return len(l.Topics) > 0 && slices.Contains(swapTopics, l.Topics[0])
	})
	return tx, true
}

func addressOf(s string) (activity.Address, error) {
	var a activity.Address
	b, err := DecodeHex(s)
	if err != nil {
		return a, err
	}
	if len(b) != len(a) {
		return a, errShortData
	}
	copy(a[:], b)
	return a, nil
}

// receiptTickets decodes the ticket purchases in a receipt set. An undecodable one is skipped, not an
// error: any contract can emit this topic, and none may stop the live path by emitting it badly.
func receiptTickets(receipts []rawReceipt) []TicketPurchase {
	var out []TicketPurchase
	for _, r := range receipts {
		for _, l := range r.Logs {
			if len(l.Topics) == 0 || l.Topics[0] != ticketsPurchasedTopic {
				continue
			}
			parsed, err := l.log()
			if err != nil {
				continue
			}
			if p, err := DecodeTicketPurchase(parsed); err == nil {
				out = append(out, *p)
			}
		}
	}
	return out
}
