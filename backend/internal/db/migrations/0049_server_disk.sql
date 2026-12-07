-- Dashboard «Server holati»: one disk sample per day, for the «how long will the
-- free space last» forecast (growth over the last weeks).
CREATE TABLE IF NOT EXISTS server_disk_daily (
    day        DATE        PRIMARY KEY,
    used_bytes BIGINT      NOT NULL,
    total_bytes BIGINT     NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
