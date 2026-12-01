-- Log records produced by every source the application listens to.
--
-- One table holds them all. Which listener produced a record, and which group it belongs to, live in detail rather than
-- in a column: detail is whatever the serializer wrote, so a reader that wants to tell records apart deserializes it
-- instead of the schema promising a shape it cannot enforce.
--
-- level stores the slog.Level value as is, so a record reaches the table without a translation step and a floor of
-- "warn" becomes "level >= 4". The four standard levels are debug -4, info 0, warn 4 and error 8; the wider range
-- leaves room for a custom level, which slog allows between the same bounds.

CREATE TABLE IF NOT EXISTS log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    level      INTEGER NOT NULL CHECK (level BETWEEN -128 AND 127), -- slog.Level: debug -4, info 0, warn 4, error 8
    msg        TEXT    NOT NULL CHECK (length(trim(msg)) > 0),
    detail     TEXT    NOT NULL DEFAULT '',                         -- whatever the serializer wrote, possibly several lines
    created_at INTEGER NOT NULL CHECK (created_at > 0)              -- milliseconds since the epoch
);

-- The level floor narrows a time range, so it sits before the instant: the index still serves a request that only
-- filters by time, and ordering inside the index lets the range scan come out sorted.
CREATE INDEX IF NOT EXISTS idx_log_level_created ON log (level, created_at);

-- A request that filters by nothing but time is common too, and it reads better from an index of its own than from a
-- scan of the range above.
CREATE INDEX IF NOT EXISTS idx_log_created ON log (created_at);
