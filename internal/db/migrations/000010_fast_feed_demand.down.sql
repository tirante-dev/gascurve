-- Both columns are recoverable from the purchase logs.

DROP INDEX fast_feed_purchases_round;

ALTER TABLE fast_feed_purchases
    DROP COLUMN wanted,
    DROP COLUMN key_hash;
