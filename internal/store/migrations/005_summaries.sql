-- Running summaries of long chats. A summary stands in for every message on
-- the branch up to and including through_message_id when the chat no longer
-- fits the model's context window. Branches share their beginnings, so the
-- right summary for a branch is the furthest one whose message is on it.
CREATE TABLE summaries (
  id                 INTEGER PRIMARY KEY,
  conversation_id    TEXT    NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  through_message_id TEXT    NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  content            TEXT    NOT NULL,
  model_name         TEXT    NOT NULL,
  created_at         INTEGER NOT NULL
);
CREATE INDEX summaries_conv ON summaries(conversation_id);
