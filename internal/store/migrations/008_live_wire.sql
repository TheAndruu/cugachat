-- Live Wire: news feeds read on a schedule and summarized for each person.
-- Nothing here is meant to last: see Store.PruneLive.

-- A feed. Its row is shared by everyone who follows it, so it's read once per
-- refresh. suggested = 1 puts it on the admin's list, which everyone can pick
-- from; the others are private to the people who added them.
CREATE TABLE live_sources (
  id            INTEGER PRIMARY KEY AUTOINCREMENT, -- never used again: a refresh may still be reading a source that was removed
  url           TEXT    NOT NULL UNIQUE,
  site_url      TEXT    NOT NULL DEFAULT '',
  title         TEXT    NOT NULL,
  suggested     INTEGER NOT NULL DEFAULT 0,
  etag          TEXT    NOT NULL DEFAULT '',
  last_modified TEXT    NOT NULL DEFAULT '',
  checked_at    INTEGER NOT NULL DEFAULT 0,
  error         TEXT    NOT NULL DEFAULT '', -- why the last check failed
  failures      INTEGER NOT NULL DEFAULT 0,  -- in a row
  retry_at      INTEGER NOT NULL DEFAULT 0,  -- not checked before this
  created_at    INTEGER NOT NULL
);

CREATE TABLE live_subscriptions (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  source_id  INTEGER NOT NULL REFERENCES live_sources(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, source_id)
);
CREATE INDEX live_subscriptions_source ON live_subscriptions(source_id);

-- What the feeds listed in the last week, shared like the sources.
CREATE TABLE live_items (
  id           INTEGER PRIMARY KEY,
  source_id    INTEGER NOT NULL REFERENCES live_sources(id) ON DELETE CASCADE,
  key          TEXT    NOT NULL,           -- the link, cleaned up: the same story in two feeds has the same key
  url          TEXT    NOT NULL,
  title        TEXT    NOT NULL,
  excerpt      TEXT    NOT NULL DEFAULT '',
  image_url    TEXT    NOT NULL DEFAULT '',
  skipped      INTEGER NOT NULL DEFAULT 0, -- locked or unreadable: never offered to anyone
  tries        INTEGER NOT NULL DEFAULT 0, -- failed attempts to read the article
  published_at INTEGER NOT NULL,
  found_at     INTEGER NOT NULL,
  UNIQUE (source_id, key)
);

-- Items a person's feed is done with, whether they made it in or not. Kept
-- longer than the entries, or items a feed still lists would come back.
CREATE TABLE live_seen (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  key     TEXT    NOT NULL,
  seen_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, key)
) WITHOUT ROWID;

-- One story in one person's feed. Never changed once written.
CREATE TABLE live_entries (
  id           INTEGER PRIMARY KEY AUTOINCREMENT, -- newest last: the feed's order
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title        TEXT    NOT NULL,
  summary      TEXT    NOT NULL,
  topics       TEXT    NOT NULL DEFAULT '[]', -- JSON; suggestions for the exclude list
  image        TEXT    NOT NULL DEFAULT '',   -- file name in the images dir
  published_at INTEGER NOT NULL,              -- its newest article
  created_at   INTEGER NOT NULL
);
CREATE INDEX live_entries_user ON live_entries(user_id, id);

CREATE TABLE live_entry_links (
  entry_id INTEGER NOT NULL REFERENCES live_entries(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  source   TEXT    NOT NULL,
  title    TEXT    NOT NULL,
  url      TEXT    NOT NULL,
  PRIMARY KEY (entry_id, position)
) WITHOUT ROWID;

CREATE TABLE live_prefs (
  user_id   INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  excludes  TEXT    NOT NULL DEFAULT '[]', -- JSON list of topics
  opened_at INTEGER NOT NULL DEFAULT 0     -- when they last opened Live Wire, for the unread count
);

-- Recent refreshes, for the admin. Totals only: sources are private.
CREATE TABLE live_runs (
  id          INTEGER PRIMARY KEY,
  manual      INTEGER NOT NULL DEFAULT 0,
  started_at  INTEGER NOT NULL,
  finished_at INTEGER NOT NULL DEFAULT 0,
  sources     INTEGER NOT NULL DEFAULT 0,
  failed      INTEGER NOT NULL DEFAULT 0,
  items       INTEGER NOT NULL DEFAULT 0,
  entries     INTEGER NOT NULL DEFAULT 0,
  error       TEXT    NOT NULL DEFAULT ''
);

-- Let usage record Live Wire's model calls: SQLite can't change a CHECK, so
-- the table is rebuilt.
CREATE TABLE usage_new (
  id                INTEGER PRIMARY KEY,
  user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  message_id        TEXT    REFERENCES messages(id) ON DELETE SET NULL,
  model_name        TEXT    NOT NULL,
  kind              TEXT    NOT NULL CHECK (kind IN ('chat', 'title', 'live')),
  prompt_tokens     INTEGER NOT NULL DEFAULT 0,
  completion_tokens INTEGER NOT NULL DEFAULT 0,
  cost_cents        REAL    NOT NULL DEFAULT 0,
  created_at        INTEGER NOT NULL,
  provider          TEXT    NOT NULL DEFAULT ''
);
INSERT INTO usage_new (id, user_id, message_id, model_name, kind, prompt_tokens, completion_tokens, cost_cents, created_at, provider)
  SELECT id, user_id, message_id, model_name, kind, prompt_tokens, completion_tokens, cost_cents, created_at, provider FROM usage;
DROP TABLE usage;
ALTER TABLE usage_new RENAME TO usage;
CREATE INDEX usage_created ON usage(created_at);
-- Deleting a message looks here for its usage. Live Wire's calls have none.
CREATE INDEX usage_message ON usage(message_id) WHERE message_id IS NOT NULL;
