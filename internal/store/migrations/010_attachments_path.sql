-- Permanent deletes check whether another (forked) message still references
-- an upload file before removing it from disk.
CREATE INDEX attachments_path ON attachments(path);
