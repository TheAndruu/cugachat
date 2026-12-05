-- Timestamps are unix milliseconds.

CREATE TABLE users (
  id                   INTEGER PRIMARY KEY,
  username             TEXT    NOT NULL UNIQUE COLLATE NOCASE,
  display_name         TEXT    NOT NULL DEFAULT '',
  password_hash        TEXT    NOT NULL,
  role                 TEXT    NOT NULL CHECK (role IN ('admin', 'user')),
  must_change_password INTEGER NOT NULL DEFAULT 0,
  disabled             INTEGER NOT NULL DEFAULT 0,
  settings             TEXT    NOT NULL DEFAULT '{}',
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL
);

CREATE TABLE sessions (
  token_hash   BLOB    PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  user_agent   TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE providers (
  id            TEXT    PRIMARY KEY,             -- 'deepinfra'
  api_key_enc   BLOB,
  api_key_last4 TEXT    NOT NULL DEFAULT '',
  updated_at    INTEGER NOT NULL
);

CREATE TABLE models (
  id                    INTEGER PRIMARY KEY,
  provider              TEXT    NOT NULL,
  name                  TEXT    NOT NULL,          -- provider's model id
  display_name          TEXT    NOT NULL DEFAULT '',
  description           TEXT    NOT NULL DEFAULT '',
  enabled               INTEGER NOT NULL DEFAULT 0,
  zdr                   INTEGER NOT NULL DEFAULT 0,
  available             INTEGER NOT NULL DEFAULT 1, -- present in the last sync
  deprecated            INTEGER NOT NULL DEFAULT 0,
  supports_tools        INTEGER NOT NULL DEFAULT 0,
  supports_vision       INTEGER NOT NULL DEFAULT 0,
  context_length        INTEGER NOT NULL DEFAULT 0,
  input_cents_per_mtok  REAL    NOT NULL DEFAULT 0,
  output_cents_per_mtok REAL    NOT NULL DEFAULT 0,
  flag                  TEXT    NOT NULL DEFAULT '', -- why it was auto-disabled, if it was
  synced_at             INTEGER NOT NULL DEFAULT 0,
  UNIQUE (provider, name)
);

CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE folders (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name       TEXT    NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE INDEX folders_user ON folders(user_id);

CREATE TABLE conversations (
  id              TEXT    PRIMARY KEY,
  user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  folder_id       INTEGER REFERENCES folders(id) ON DELETE SET NULL,
  title           TEXT    NOT NULL DEFAULT '',
  model_id        INTEGER REFERENCES models(id) ON DELETE SET NULL,
  system_prompt   TEXT    NOT NULL DEFAULT '',
  current_leaf_id TEXT,
  pinned          INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  deleted_at      INTEGER
);
CREATE INDEX conversations_user ON conversations(user_id, deleted_at, updated_at);

-- A conversation is a tree of messages: editing a user message or
-- regenerating a reply creates a sibling under the same parent.
-- An assistant message holds a whole turn, including any tool steps (JSON).
CREATE TABLE messages (
  id              TEXT    PRIMARY KEY,
  conversation_id TEXT    NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  parent_id       TEXT    REFERENCES messages(id) ON DELETE CASCADE,
  role            TEXT    NOT NULL CHECK (role IN ('user', 'assistant')),
  content         TEXT    NOT NULL DEFAULT '',
  reasoning       TEXT    NOT NULL DEFAULT '',
  tool_steps      TEXT    NOT NULL DEFAULT '[]',
  status          TEXT    NOT NULL DEFAULT 'done'
                  CHECK (status IN ('streaming', 'done', 'stopped', 'error', 'interrupted')),
  error           TEXT    NOT NULL DEFAULT '',
  model_name      TEXT    NOT NULL DEFAULT '',
  web_search      INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL
);
CREATE INDEX messages_conversation ON messages(conversation_id, created_at);
CREATE INDEX messages_parent ON messages(parent_id);

CREATE VIRTUAL TABLE messages_fts USING fts5(
  content,
  content = 'messages',
  content_rowid = 'rowid',
  tokenize = 'porter unicode61 remove_diacritics 2'
);
CREATE TRIGGER messages_ai AFTER INSERT ON messages BEGIN
  INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;
CREATE TRIGGER messages_ad AFTER DELETE ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
END;
CREATE TRIGGER messages_au AFTER UPDATE OF content ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
  INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;

CREATE TABLE attachments (
  id             TEXT    PRIMARY KEY,
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  message_id     TEXT    REFERENCES messages(id) ON DELETE CASCADE, -- NULL until sent
  kind           TEXT    NOT NULL CHECK (kind IN ('image', 'file')),
  filename       TEXT    NOT NULL,
  mime           TEXT    NOT NULL,
  size           INTEGER NOT NULL,
  path           TEXT    NOT NULL, -- relative to the uploads dir
  extracted_text TEXT    NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL
);
CREATE INDEX attachments_message ON attachments(message_id);
CREATE INDEX attachments_user ON attachments(user_id);

-- Usage outlives purged conversations so monthly cost history stays intact.
CREATE TABLE usage (
  id                INTEGER PRIMARY KEY,
  user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  message_id        TEXT    REFERENCES messages(id) ON DELETE SET NULL,
  model_name        TEXT    NOT NULL,
  kind              TEXT    NOT NULL CHECK (kind IN ('chat', 'title')),
  prompt_tokens     INTEGER NOT NULL DEFAULT 0,
  completion_tokens INTEGER NOT NULL DEFAULT 0,
  cost_cents        REAL    NOT NULL DEFAULT 0,
  created_at        INTEGER NOT NULL
);
CREATE INDEX usage_created ON usage(created_at);
