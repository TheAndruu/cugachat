-- Deleting a source conversation clears forked_from_message_id on its forks
-- for each deleted message, so index that lookup.
CREATE INDEX conversations_forked_from_message ON conversations(forked_from_message_id);
