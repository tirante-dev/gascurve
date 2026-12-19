-- Everything dropped here is recoverable from receipts and logs. The decoded
-- setCollectTips rows are kept: they read correctly under the older schema too.

DROP TABLE fast_feed_purchases;

ALTER TABLE buckets DROP COLUMN activity;
ALTER TABLE blocks DROP COLUMN activity;
