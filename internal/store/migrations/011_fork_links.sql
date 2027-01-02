-- Provenance for forked chats: where the fork came from and at which reply.
ALTER TABLE conversations ADD COLUMN forked_from_id TEXT REFERENCES conversations(id) ON DELETE SET NULL;
ALTER TABLE conversations ADD COLUMN forked_from_message_id TEXT REFERENCES messages(id) ON DELETE SET NULL;
CREATE INDEX conversations_forked_from ON conversations(forked_from_id);
