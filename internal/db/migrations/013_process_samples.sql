CREATE TABLE IF NOT EXISTS process_samples (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL,
    username    TEXT    NOT NULL DEFAULT '',
    cpu_pct     REAL    NOT NULL DEFAULT 0,
    mem_rss_kb  INTEGER NOT NULL DEFAULT 0,
    io_read_b   INTEGER NOT NULL DEFAULT 0,
    io_write_b  INTEGER NOT NULL DEFAULT 0,
    sampled_at  TEXT    NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_ps_sampled ON process_samples(sampled_at);
CREATE INDEX IF NOT EXISTS idx_ps_name    ON process_samples(name, sampled_at);
