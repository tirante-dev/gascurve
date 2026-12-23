package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/tirante-dev/gascurve/internal/activity"
	"github.com/tirante-dev/gascurve/internal/model"
)

// bucketContracts is how many contracts a bucket keeps by tips, and again by gas.
const bucketContracts = 200

// Activity maps the BYTEA activity columns. A nil record is SQL NULL: unknown, never an empty window.
type Activity struct {
	*activity.Record
}

func (a Activity) Value() (driver.Value, error) {
	if a.Record == nil {
		return nil, nil
	}
	return a.Encode()
}

func (a *Activity) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		a.Record = nil
		return nil
	case []byte:
		r, err := activity.Decode(v)
		if err != nil {
			return err
		}
		a.Record = r
		return nil
	default:
		return fmt.Errorf("activity: cannot scan %T", src)
	}
}

// MergeActivity merges records into a new one, unknown as soon as any of them is.
func MergeActivity(parts ...Activity) Activity {
	out := activity.New()
	for _, p := range parts {
		if p.Record == nil {
			return Activity{}
		}
		out.Merge(p.Record)
	}
	out.Trim(bucketContracts)
	return Activity{out}
}

// ActivityBucket is the activity of one stored bucket.
type ActivityBucket struct {
	Start    time.Time `db:"bucket_start"`
	Blocks   int64     `db:"blocks"`
	Activity Activity  `db:"activity"`
}

// TicketPurchase is a row of the fast_feed_purchases table.
type TicketPurchase struct {
	ChainID     uint64    `db:"chain_id"`
	BlockNumber uint64    `db:"block_number"`
	LogIndex    uint64    `db:"log_index"`
	TxHash      string    `db:"tx_hash"`
	TS          time.Time `db:"ts"`
	Buyer       string    `db:"buyer"`
	Round       uint64    `db:"round"`
	Price       Wei       `db:"price"`
	Tickets     uint64    `db:"tickets"`
	// Wanted and KeyHash are NULL on a row stored before they were kept and not read again yet.
	Wanted  sql.NullInt64  `db:"wanted"`
	KeyHash sql.NullString `db:"key_hash"`
}

// Sale renders the purchase as the live tick and the API publish it, wanting at most roundMax tickets.
func (t *TicketPurchase) Sale(roundMax uint64) model.TicketSale {
	out := model.TicketSale{
		At: t.TS.UTC().Format(time.RFC3339), TxHash: t.TxHash, LogIndex: t.LogIndex, Buyer: t.Buyer,
		Round: t.Round, Price: t.Price.String(), Tickets: t.Tickets,
	}
	if t.Wanted.Valid {
		wanted := min(uint64(t.Wanted.Int64), max(t.Tickets, roundMax))
		out.Wanted = &wanted
	}
	return out
}

// TicketTotals are the recorded Fast Feed sales of a chain. Amounts are in the contract's token.
type TicketTotals struct {
	Tickets      uint64 `db:"tickets"`
	Revenue      Wei    `db:"revenue"`
	Buyers       uint64 `db:"buyers"`
	RoundTickets uint64 `db:"round_tickets"`
	DayRevenue   Wei    `db:"day_revenue"`
	// PrevTickets and PrevBuyers are the sales of the round before, whose tickets give access during
	// this one.
	PrevTickets uint64 `db:"prev_tickets"`
	PrevBuyers  uint64 `db:"prev_buyers"`
}

// TicketRound is the sales of one round. Renewed is the tickets bought by an address up to the number
// it bought in the round before. Wanted is NULL while any purchase in it lacks one.
type TicketRound struct {
	Round     uint64        `db:"round"`
	FirstSale time.Time     `db:"first_sale"`
	Price     Wei           `db:"price"`
	Tickets   uint64        `db:"tickets"`
	Buyers    uint64        `db:"buyers"`
	Renewed   uint64        `db:"renewed"`
	Revenue   Wei           `db:"revenue"`
	Wanted    sql.NullInt64 `db:"wanted"`
}

// TicketBuyer is what one address bought since a round.
type TicketBuyer struct {
	Buyer     string `db:"buyer"`
	Tickets   uint64 `db:"tickets"`
	Rounds    uint64 `db:"rounds"`
	Spent     Wei    `db:"spent"`
	LastRound uint64 `db:"last_round"`
}

// TicketBuyerTotals counts the addresses that bought since a round. NewBuyers had never bought before
// it. Keys is NULL while any purchase counted lacks its key.
type TicketBuyerTotals struct {
	Buyers    uint64        `db:"buyers"`
	NewBuyers uint64        `db:"new_buyers"`
	Keys      sql.NullInt64 `db:"keys"`
}

// TicketSpan is the first and last round ever sold and the first with a sale since a time, NULL without one.
type TicketSpan struct {
	First sql.NullInt64 `db:"first"`
	Since sql.NullInt64 `db:"since"`
	Last  sql.NullInt64 `db:"last"`
}

// TicketWindow places a span of time among the rounds sold: the last round with a sale before it, the
// first and last with one inside it, and the first with one after it.
type TicketWindow struct {
	Before sql.NullInt64 `db:"before"`
	First  sql.NullInt64 `db:"first"`
	Last   sql.NullInt64 `db:"last"`
	After  sql.NullInt64 `db:"after"`
}

// SeatCost is what one ticket in every round of a span cost. Rounds counts those with a sale, the only
// ones whose price is recorded.
type SeatCost struct {
	Rounds uint64 `db:"rounds"`
	Cost   Wei    `db:"cost"`
}

// rebuildActivity recomputes the activity of buckets RebuildBuckets just wrote: a minute from its block
// rows, a wider bucket from the stored ones a resolution finer, which callers rebuild first. The merge
// is Go's because the records are encoded. The finer buckets stand in for the rows only while they hold
// as many blocks as the bucket does.
func (p *Postgres) rebuildActivity(ctx context.Context, chainID uint64, resolution string, starts []time.Time) error {
	source := `SELECT ts AS part_start, 1::BIGINT AS blocks, activity FROM blocks WHERE chain_id = $1 AND $4 = ''`
	finer := ""
	if i := slices.Index(ResolutionOrder, resolution); i > 0 {
		source = `SELECT bucket_start AS part_start, blocks, activity FROM buckets WHERE chain_id = $1 AND resolution = $4`
		finer = ResolutionOrder[i-1]
	}
	rows, err := selectAll[struct {
		Index    int      `db:"i"`
		Want     int64    `db:"want"`
		Blocks   int64    `db:"blocks"`
		Activity Activity `db:"activity"`
	}](ctx, p, `
		SELECT k.i - 1 AS i, b.blocks AS want, part.blocks, part.activity
		FROM unnest($3::TIMESTAMPTZ[]) WITH ORDINALITY AS k (bucket_start, i)
		JOIN buckets b ON b.chain_id = $1 AND b.resolution = $2 AND b.bucket_start = k.bucket_start
		JOIN LATERAL (`+source+`) part ON part.part_start >= k.bucket_start AND part.part_start < k.bucket_start + make_interval(secs => $5)`,
		chainID, resolution, pq.Array(starts), finer, int64(Resolutions[resolution]/time.Second))
	if err != nil {
		return fmt.Errorf("read %s activity: %w", resolution, err)
	}
	parts, held, want := make([][]Activity, len(starts)), make([]int64, len(starts)), make([]int64, len(starts))
	for _, row := range rows {
		parts[row.Index] = append(parts[row.Index], row.Activity)
		held[row.Index] += row.Blocks
		want[row.Index] = row.Want
	}
	merged := make([]Activity, len(starts))
	for i := range starts {
		if held[i] == want[i] {
			merged[i] = MergeActivity(parts[i]...)
		}
	}
	return p.writeActivity(ctx, chainID, resolution, starts, merged)
}

// writeActivity stores one record per start. The array writes an unknown one as empty bytes, which no
// record encodes to, hence the NULLIF.
func (p *Postgres) writeActivity(ctx context.Context, chainID uint64, resolution string, starts []time.Time, records []Activity) error {
	raw := make([][]byte, len(records))
	for i, r := range records {
		if r.Record == nil {
			continue
		}
		var err error
		if raw[i], err = r.Encode(); err != nil {
			return err
		}
	}
	if _, err := p.exec(ctx, `
		UPDATE buckets SET activity = NULLIF(v.activity, '')
		FROM (SELECT unnest($3::TIMESTAMPTZ[]) AS bucket_start, unnest($4::BYTEA[]) AS activity) v
		WHERE buckets.chain_id = $1 AND buckets.resolution = $2 AND buckets.bucket_start = v.bucket_start`,
		chainID, resolution, pq.Array(starts), pq.ByteaArray(raw)); err != nil {
		return fmt.Errorf("write %s activity: %w", resolution, err)
	}
	return nil
}

// foldActivity merges each partial bucket's activity with the stored one's, read before the fold adds
// the blocks: a bucket not stored yet takes the partial's as it is. A layer holds one row per key.
func (p *Postgres) foldActivity(ctx context.Context, batch []Bucket) ([]Activity, error) {
	chains, resolutions, starts := make([]int64, len(batch)), make([]string, len(batch)), make([]time.Time, len(batch))
	for i, b := range batch {
		chains[i], resolutions[i], starts[i] = int64(b.ChainID), b.Resolution, b.BucketStart
	}
	stored, err := selectAll[struct {
		Index    int      `db:"i"`
		Activity Activity `db:"activity"`
	}](ctx, p, `
		SELECT k.i - 1 AS i, b.activity
		FROM unnest($1::BIGINT[], $2::TEXT[], $3::TIMESTAMPTZ[]) WITH ORDINALITY AS k (chain_id, resolution, bucket_start, i)
		JOIN buckets b USING (chain_id, resolution, bucket_start)
		WHERE b.blocks > 0`, pq.Array(chains), pq.Array(resolutions), pq.Array(starts))
	if err != nil {
		return nil, err
	}
	out := make([]Activity, len(batch))
	for i, b := range batch {
		out[i] = MergeActivity(b.Activity)
	}
	for _, row := range stored {
		out[row.Index] = MergeActivity(row.Activity, batch[row.Index].Activity)
	}
	return out, nil
}

// ActivityBuckets returns the activity of buckets with from <= bucket_start < to, ascending.
func (p *Postgres) ActivityBuckets(ctx context.Context, chainID uint64, resolution string, from, to time.Time) ([]ActivityBucket, error) {
	return selectAll[ActivityBucket](ctx, p, `
		SELECT bucket_start, blocks, activity FROM buckets
		WHERE chain_id = $1 AND resolution = $2 AND bucket_start >= $3 AND bucket_start < $4 ORDER BY bucket_start`,
		chainID, resolution, from, to)
}

// FirstBucket returns the start of the oldest bucket at resolution holding blocks, false when none does.
func (p *Postgres) FirstBucket(ctx context.Context, chainID uint64, resolution string) (time.Time, bool, error) {
	row, err := getOne[struct {
		Start time.Time `db:"bucket_start"`
	}](ctx, p, `SELECT bucket_start FROM buckets WHERE chain_id = $1 AND resolution = $2 AND blocks > 0 ORDER BY bucket_start LIMIT 1`,
		chainID, resolution)
	if err != nil || row == nil {
		return time.Time{}, false, err
	}
	return row.Start.UTC(), true, nil
}

// BlockActivity returns the activity of every block over (from, to].
func (p *Postgres) BlockActivity(ctx context.Context, chainID uint64, from, to time.Time) ([]Activity, error) {
	return selectAll[Activity](ctx, p, `SELECT activity FROM blocks WHERE chain_id = $1 AND ts > $2 AND ts <= $3`, chainID, from, to)
}

// SetActivity writes activity onto stored rows still lacking it. The hash ties each record to the block
// it was read from, so a row replaced by a reorg since is left alone.
func (p *Postgres) SetActivity(ctx context.Context, chainID uint64, blocks []Block) error {
	if len(blocks) == 0 {
		return nil
	}
	numbers, hashes, raw := make([]int64, len(blocks)), make([]string, len(blocks)), make([][]byte, len(blocks))
	for i, b := range blocks {
		if b.Number > math.MaxInt64 {
			return fmt.Errorf("set activity: block %d is outside the range the column holds", b.Number)
		}
		numbers[i], hashes[i] = int64(b.Number), b.Hash
		if b.Activity.Record == nil {
			continue
		}
		var err error
		if raw[i], err = b.Activity.Encode(); err != nil {
			return err
		}
	}
	if _, err := p.exec(ctx, `
		UPDATE blocks SET activity = NULLIF(v.activity, '')
		FROM (SELECT unnest($2::BIGINT[]) AS number, unnest($3::TEXT[]) AS hash, unnest($4::BYTEA[]) AS activity) v
		WHERE blocks.chain_id = $1 AND blocks.number = v.number AND blocks.hash = v.hash AND blocks.activity IS NULL`,
		chainID, pq.Array(numbers), pq.Array(hashes), pq.ByteaArray(raw)); err != nil {
		return fmt.Errorf("set activity on %d blocks from %d: %w", len(blocks), blocks[0].Number, err)
	}
	return nil
}

// ActivityFill is a record merged from exactly Blocks blocks, for the bucket starting at Start.
type ActivityFill struct {
	Start    time.Time
	Blocks   int64
	Activity Activity
}

// NewestActivityGap returns the start of the newest bucket over [from, to) that holds blocks but no
// activity, a 1m bucket only from minutesFrom on, since older minutes are cleared by prune anyway.
func (p *Postgres) NewestActivityGap(ctx context.Context, chainID uint64, from, to, minutesFrom time.Time) (time.Time, bool, error) {
	// One backward seek on the primary key per resolution: a single query over all three cannot use
	// the key's order, so it would sort every bucket in the window on each hour of the pass.
	row, err := getOne[struct {
		Start sql.NullTime `db:"bucket_start"`
	}](ctx, p, `
		SELECT max(bucket_start) AS bucket_start FROM (
			(SELECT bucket_start FROM buckets WHERE chain_id = $1 AND resolution = $4
				AND bucket_start >= $2 AND bucket_start < $3 AND blocks > 0 AND activity IS NULL
				ORDER BY bucket_start DESC LIMIT 1)
			UNION ALL
			(SELECT bucket_start FROM buckets WHERE chain_id = $1 AND resolution = $5
				AND bucket_start >= $2 AND bucket_start < $3 AND blocks > 0 AND activity IS NULL
				ORDER BY bucket_start DESC LIMIT 1)
			UNION ALL
			(SELECT bucket_start FROM buckets WHERE chain_id = $1 AND resolution = $6
				AND bucket_start >= GREATEST($2, $7) AND bucket_start < $3 AND blocks > 0 AND activity IS NULL
				ORDER BY bucket_start DESC LIMIT 1)
		) newest`, chainID, from, to, Resolution1h, Resolution15m, Resolution1m, minutesFrom)
	if err != nil || row == nil || !row.Start.Valid {
		return time.Time{}, false, err
	}
	return row.Start.Time.UTC(), true, nil
}

// FillActivity writes each record onto its bucket only while that bucket has none and still holds
// exactly the blocks the record was merged from, so a window that has changed since is left alone.
func (p *Postgres) FillActivity(ctx context.Context, chainID uint64, resolution string, fills []ActivityFill) error {
	starts, blocks, raw := make([]time.Time, 0, len(fills)), make([]int64, 0, len(fills)), make([][]byte, 0, len(fills))
	for _, f := range fills {
		if f.Activity.Record == nil {
			continue
		}
		enc, err := f.Activity.Encode()
		if err != nil {
			return err
		}
		starts, blocks, raw = append(starts, f.Start), append(blocks, f.Blocks), append(raw, enc)
	}
	if len(starts) == 0 {
		return nil
	}
	if _, err := p.exec(ctx, `
		UPDATE buckets SET activity = v.activity
		FROM (SELECT unnest($3::TIMESTAMPTZ[]) AS bucket_start, unnest($4::BIGINT[]) AS blocks, unnest($5::BYTEA[]) AS activity) v
		WHERE buckets.chain_id = $1 AND buckets.resolution = $2 AND buckets.bucket_start = v.bucket_start
			AND buckets.blocks = v.blocks AND buckets.activity IS NULL`,
		chainID, resolution, pq.Array(starts), pq.Array(blocks), pq.ByteaArray(raw)); err != nil {
		return fmt.Errorf("fill %s activity: %w", resolution, err)
	}
	return nil
}

// PruneMinuteActivity clears the activity of 1m buckets before t. No range reads minutes that old, and
// they would be most of what the column stores.
func (p *Postgres) PruneMinuteActivity(ctx context.Context, chainID uint64, before time.Time) (int64, error) {
	res, err := p.exec(ctx, `UPDATE buckets SET activity = NULL WHERE chain_id = $1 AND resolution = $2 AND bucket_start < $3 AND activity IS NOT NULL`,
		chainID, Resolution1m, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// InsertTicketPurchases records purchases. The live path and the log scan both see the same events, so a
// stored one is left alone, unless it predates the order's wanted tickets and key: those are filled in.
func (p *Postgres) InsertTicketPurchases(ctx context.Context, rows []TicketPurchase) error {
	const columns = 11
	type eventKey struct{ chainID, block, index uint64 }
	for _, layer := range uniqueLayers(rows, func(r TicketPurchase) eventKey { return eventKey{r.ChainID, r.BlockNumber, r.LogIndex} }) {
		for from := 0; from < len(layer); from += postgresBatchParameters / columns {
			batch := layer[from:min(from+postgresBatchParameters/columns, len(layer))]
			args := make([]any, 0, len(batch)*columns)
			for _, r := range batch {
				args = append(args, r.ChainID, r.BlockNumber, r.LogIndex, r.TxHash, r.TS, r.Buyer, r.Round, r.Price, r.Tickets, r.Wanted, r.KeyHash)
			}
			if _, err := p.exec(ctx, `
				INSERT INTO fast_feed_purchases (chain_id, block_number, log_index, tx_hash, ts, buyer, round, price, tickets, wanted, key_hash)
				VALUES `+valueTuples(len(batch), columns)+`
				ON CONFLICT (chain_id, block_number, log_index) DO UPDATE SET wanted = EXCLUDED.wanted, key_hash = EXCLUDED.key_hash
				WHERE fast_feed_purchases.wanted IS NULL`, args...); err != nil {
				return fmt.Errorf("insert %d ticket purchases: %w", len(batch), err)
			}
		}
	}
	return nil
}

// TicketBucket is the Fast Feed sales of one step. Amounts are in the contract's token.
type TicketBucket struct {
	T        time.Time `db:"t"`
	Tickets  uint64    `db:"tickets"`
	Buyers   uint64    `db:"buyers"`
	Revenue  Wei       `db:"revenue"`
	PriceMin Wei       `db:"price_min"`
	PriceMax Wei       `db:"price_max"`
}

// TicketBuckets aggregates the recorded sales over [from, to) in steps aligned to the unix epoch,
// ascending, leaving out steps with no sale.
func (p *Postgres) TicketBuckets(ctx context.Context, chainID uint64, from, to time.Time, step time.Duration) ([]TicketBucket, error) {
	out, err := selectAll[TicketBucket](ctx, p, `
		SELECT to_timestamp(floor(extract(epoch FROM ts) / $4) * $4) AS t,
			sum(tickets)::BIGINT AS tickets, count(DISTINCT buyer) AS buyers,
			sum(price * tickets) AS revenue, min(price) AS price_min, max(price) AS price_max
		FROM fast_feed_purchases WHERE chain_id = $1 AND ts >= $2 AND ts < $3
		GROUP BY 1 ORDER BY 1`, chainID, from, to, int64(step/time.Second))
	for i := range out {
		out[i].T = out[i].T.UTC()
	}
	return out, err
}

// TicketTotals sums every recorded sale, with the round's tickets and the revenue since a time.
func (p *Postgres) TicketTotals(ctx context.Context, chainID, round uint64, since time.Time) (TicketTotals, error) {
	out, err := getOne[TicketTotals](ctx, p, `
		SELECT COALESCE(sum(tickets), 0)::BIGINT AS tickets,
			COALESCE(sum(price * tickets), 0) AS revenue,
			count(DISTINCT buyer) AS buyers,
			COALESCE(sum(tickets) FILTER (WHERE round = $2), 0)::BIGINT AS round_tickets,
			COALESCE(sum(tickets) FILTER (WHERE round = $2 - 1), 0)::BIGINT AS prev_tickets,
			count(DISTINCT buyer) FILTER (WHERE round = $2 - 1) AS prev_buyers,
			COALESCE(sum(price * tickets) FILTER (WHERE ts > $3), 0) AS day_revenue
		FROM fast_feed_purchases WHERE chain_id = $1`, chainID, roundArg(round), since)
	if err != nil || out == nil {
		return TicketTotals{}, err
	}
	return *out, nil
}

// roundArg fits a round into the BIGINT it is stored as.
func roundArg(round uint64) int64 { return int64(min(round, math.MaxInt64)) }

// RecentTickets lists the newest purchases, newest first.
func (p *Postgres) RecentTickets(ctx context.Context, chainID uint64, limit int) ([]TicketPurchase, error) {
	return selectAll[TicketPurchase](ctx, p, `
		SELECT chain_id, block_number, log_index, tx_hash, ts, buyer, round, price, tickets, wanted, key_hash
		FROM fast_feed_purchases WHERE chain_id = $1
		ORDER BY block_number DESC, log_index DESC LIMIT $2`, chainID, limit)
}

// TicketSpan finds the rounds a range starts at.
func (p *Postgres) TicketSpan(ctx context.Context, chainID uint64, since time.Time) (TicketSpan, error) {
	out, err := getOne[TicketSpan](ctx, p, `
		SELECT min(round) AS first, min(round) FILTER (WHERE ts >= $2) AS since, max(round) AS last
		FROM fast_feed_purchases WHERE chain_id = $1`, chainID, since)
	if err != nil || out == nil {
		return TicketSpan{}, err
	}
	return *out, nil
}

// TicketWindow finds the rounds sold around and inside [from, to).
func (p *Postgres) TicketWindow(ctx context.Context, chainID uint64, from, to time.Time) (TicketWindow, error) {
	out, err := getOne[TicketWindow](ctx, p, `
		SELECT max(round) FILTER (WHERE ts < $2) AS before, min(round) FILTER (WHERE ts >= $2 AND ts < $3) AS first,
			max(round) FILTER (WHERE ts >= $2 AND ts < $3) AS last, min(round) FILTER (WHERE ts >= $3) AS after
		FROM fast_feed_purchases WHERE chain_id = $1`, chainID, from, to)
	if err != nil || out == nil {
		return TicketWindow{}, err
	}
	return *out, nil
}

// TicketRounds aggregates the sales of each round in [from, to), ascending, leaving out rounds with no
// sale. It reads one round further back to know what the first one renewed. An order counts as wanting at
// most roundMax tickets, since buyers may ask for any number.
func (p *Postgres) TicketRounds(ctx context.Context, chainID, from, to, roundMax uint64) ([]TicketRound, error) {
	return selectAll[TicketRound](ctx, p, `
		WITH held AS (
			SELECT round, buyer, sum(tickets) AS tickets, min(ts) AS first_sale, max(price) AS price,
				sum(price * tickets) AS revenue, sum(least(wanted, greatest(tickets, $3::BIGINT))) AS wanted, bool_and(wanted IS NOT NULL) AS known
			FROM fast_feed_purchases WHERE chain_id = $1 AND round >= $2::BIGINT - 1 AND round < $4
			GROUP BY round, buyer
		), linked AS (
			SELECT held.*, lag(round) OVER w AS prev_round, lag(tickets) OVER w AS prev_tickets
			FROM held WINDOW w AS (PARTITION BY buyer ORDER BY round)
		)
		SELECT round, min(first_sale) AS first_sale, max(price) AS price, sum(tickets)::BIGINT AS tickets, count(*) AS buyers,
			COALESCE(sum(least(tickets, prev_tickets)) FILTER (WHERE prev_round = round - 1), 0)::BIGINT AS renewed,
			sum(revenue) AS revenue, CASE WHEN bool_and(known) THEN sum(wanted)::BIGINT END AS wanted
		FROM linked WHERE round >= $2 GROUP BY round ORDER BY round`, chainID, roundArg(from), roundArg(roundMax), roundArg(to))
}

// TicketBuyers lists the largest buyers of the rounds in [from, to), by tickets.
func (p *Postgres) TicketBuyers(ctx context.Context, chainID, from, to uint64, limit int) ([]TicketBuyer, error) {
	return selectAll[TicketBuyer](ctx, p, `
		SELECT buyer, sum(tickets)::BIGINT AS tickets, count(DISTINCT round) AS rounds,
			sum(price * tickets) AS spent, max(round) AS last_round
		FROM fast_feed_purchases WHERE chain_id = $1 AND round >= $2 AND round < $3
		GROUP BY buyer ORDER BY 2 DESC, 4 DESC, buyer LIMIT $4`, chainID, roundArg(from), roundArg(to), limit)
}

// TicketBuyerTotals counts the buyers of the rounds in [from, to).
func (p *Postgres) TicketBuyerTotals(ctx context.Context, chainID, from, to uint64) (TicketBuyerTotals, error) {
	out, err := getOne[TicketBuyerTotals](ctx, p, `
		SELECT b.buyers, b.new_buyers, k.keys FROM (
			SELECT count(*) FILTER (WHERE last >= $2) AS buyers, count(*) FILTER (WHERE first >= $2) AS new_buyers
			FROM (SELECT min(round) AS first, max(round) AS last FROM fast_feed_purchases WHERE chain_id = $1 AND round < $3 GROUP BY buyer) seen
		) b, (
			SELECT CASE WHEN COALESCE(bool_and(key_hash IS NOT NULL), TRUE) THEN count(DISTINCT key_hash) END AS keys
			FROM fast_feed_purchases WHERE chain_id = $1 AND round >= $2 AND round < $3
		) k`, chainID, roundArg(from), roundArg(to))
	if err != nil || out == nil {
		return TicketBuyerTotals{}, err
	}
	return *out, nil
}

// SeatCost sums the price of the rounds in [from, to).
func (p *Postgres) SeatCost(ctx context.Context, chainID, from, to uint64) (SeatCost, error) {
	out, err := getOne[SeatCost](ctx, p, `
		SELECT count(*) AS rounds, COALESCE(sum(price), 0) AS cost FROM (
			SELECT max(price) AS price FROM fast_feed_purchases
			WHERE chain_id = $1 AND round >= $2 AND round < $3 GROUP BY round) r`, chainID, roundArg(from), roundArg(to))
	if err != nil || out == nil {
		return SeatCost{}, err
	}
	return *out, nil
}

// TicketTimes maps the blocks in [from, to] with a stored purchase to their timestamps.
func (p *Postgres) TicketTimes(ctx context.Context, chainID, from, to uint64) (map[uint64]time.Time, error) {
	rows, err := selectAll[struct {
		Block uint64    `db:"block_number"`
		TS    time.Time `db:"ts"`
	}](ctx, p, `
		SELECT DISTINCT block_number, ts FROM fast_feed_purchases
		WHERE chain_id = $1 AND block_number BETWEEN $2 AND $3`, chainID, from, to)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]time.Time, len(rows))
	for _, r := range rows {
		out[r.Block] = r.TS
	}
	return out, nil
}

// IncompleteTicket finds the oldest block from `from` on with a purchase stored without its order's details.
func (p *Postgres) IncompleteTicket(ctx context.Context, chainID, from uint64) (block uint64, ok bool, err error) {
	oldest, err := getOne[sql.NullInt64](ctx, p, `
		SELECT min(block_number) FROM fast_feed_purchases
		WHERE chain_id = $1 AND block_number >= $2 AND wanted IS NULL`, chainID, from)
	if err != nil || oldest == nil || !oldest.Valid {
		return 0, false, err
	}
	return uint64(oldest.Int64), true, nil
}
