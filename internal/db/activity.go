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
}

// TicketTotals are the recorded Fast Feed sales of a chain. Amounts are in the contract's token.
type TicketTotals struct {
	Tickets      uint64 `db:"tickets"`
	Revenue      Wei    `db:"revenue"`
	Buyers       uint64 `db:"buyers"`
	RoundTickets uint64 `db:"round_tickets"`
	DayRevenue   Wei    `db:"day_revenue"`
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

// InsertTicketPurchases records purchases, ignoring the ones already stored: the live path and the log
// scan both see the same events.
func (p *Postgres) InsertTicketPurchases(ctx context.Context, rows []TicketPurchase) error {
	const columns = 9
	for from := 0; from < len(rows); from += postgresBatchParameters / columns {
		batch := rows[from:min(from+postgresBatchParameters/columns, len(rows))]
		args := make([]any, 0, len(batch)*columns)
		for _, r := range batch {
			args = append(args, r.ChainID, r.BlockNumber, r.LogIndex, r.TxHash, r.TS, r.Buyer, r.Round, r.Price, r.Tickets)
		}
		if _, err := p.exec(ctx, `
			INSERT INTO fast_feed_purchases (chain_id, block_number, log_index, tx_hash, ts, buyer, round, price, tickets)
			VALUES `+valueTuples(len(batch), columns)+` ON CONFLICT DO NOTHING`, args...); err != nil {
			return fmt.Errorf("insert %d ticket purchases: %w", len(batch), err)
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
			COALESCE(sum(price * tickets) FILTER (WHERE ts > $3), 0) AS day_revenue
		FROM fast_feed_purchases WHERE chain_id = $1`, chainID, int64(min(round, math.MaxInt64)), since)
	if err != nil || out == nil {
		return TicketTotals{}, err
	}
	return *out, nil
}
