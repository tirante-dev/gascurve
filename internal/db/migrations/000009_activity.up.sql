-- Both columns are nullable without a default, so adding them rewrites nothing.
-- NULL is unknown: rows written before this migration, or a window holding one.
-- Rows still inside block retention are filled in by the collector's receipt
-- repair; older buckets need a raised history_epoch.

ALTER TABLE blocks ADD COLUMN activity BYTEA;
ALTER TABLE buckets ADD COLUMN activity BYTEA;

COMMENT ON COLUMN blocks.activity IS
    'encoded internal/activity Record of the block''s transactions; NULL when receipts were not aggregated';
COMMENT ON COLUMN buckets.activity IS
    'merged activity of the source blocks; NULL when any lacks it, and in 1m buckets past sample_retention';

-- Fast Feed ticket sales. price is per ticket in the smallest unit of the
-- token the chain's ticket contract takes, which is not ETH on every chain.
CREATE TABLE fast_feed_purchases (
    chain_id     BIGINT        NOT NULL REFERENCES networks (chain_id) ON DELETE CASCADE,
    block_number BIGINT        NOT NULL,
    log_index    BIGINT        NOT NULL,
    tx_hash      TEXT          NOT NULL,
    ts           TIMESTAMPTZ   NOT NULL,
    buyer        TEXT          NOT NULL,
    round        BIGINT        NOT NULL,
    price        NUMERIC(40,0) NOT NULL,
    tickets      BIGINT        NOT NULL,
    PRIMARY KEY (chain_id, block_number, log_index)
);

CREATE INDEX fast_feed_purchases_ts ON fast_feed_purchases (chain_id, ts);

-- Collectors that did not know setCollectTips(bool) stored its raw calldata.
UPDATE owner_actions
SET method = 'setCollectTips',
    args = jsonb_build_object('collectTips', right(args ->> 'raw', 1) = '1')
WHERE selector = '0xa858dbe2' AND args ? 'raw';
