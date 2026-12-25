-- Live Wire: sources without a feed. The page itself is read, and compared
-- with how it was last time.
ALTER TABLE live_sources ADD COLUMN page INTEGER NOT NULL DEFAULT 0; -- 1 = url is a page, not a feed

-- A story that's on the page itself, with no article to link to. Kept because
-- the page may have changed by the time it's used.
ALTER TABLE live_items ADD COLUMN body TEXT NOT NULL DEFAULT '';
-- 1 = published_at is just when it was found, until the article says better.
ALTER TABLE live_items ADD COLUMN undated INTEGER NOT NULL DEFAULT 0;

-- Each page as it was when last read: a JSON list of its passages.
CREATE TABLE live_pages (
  source_id INTEGER PRIMARY KEY REFERENCES live_sources(id) ON DELETE CASCADE,
  passages  TEXT    NOT NULL,
  read_at   INTEGER NOT NULL
);
