-- What each Fast Feed order asked for and the API key it was for. The columns are
-- NULL on rows written before this migration until the collector has read
-- their logs again, which it does by looking for the NULLs.

ALTER TABLE fast_feed_purchases
    ADD COLUMN wanted BIGINT,
    ADD COLUMN key_hash TEXT;

COMMENT ON COLUMN fast_feed_purchases.wanted IS
    'tickets the buyer asked for; above tickets when the round had fewer left';
COMMENT ON COLUMN fast_feed_purchases.key_hash IS
    'hash of the API key the tickets were bought for';

CREATE INDEX fast_feed_purchases_round ON fast_feed_purchases (chain_id, round);
