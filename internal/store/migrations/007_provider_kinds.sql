-- What kind of server a custom provider is: 'openai' (any OpenAI-compatible
-- one) or one whose own API says more about its models, such as 'ollama'.
ALTER TABLE custom_providers ADD COLUMN kind TEXT NOT NULL DEFAULT 'openai';

-- What the server last said about a model (JSON, see DetectedDetails), and
-- which of those columns the admin set instead (a JSON list), so a sync leaves
-- them alone and the admin can go back.
ALTER TABLE models ADD COLUMN detected TEXT NOT NULL DEFAULT '{}';
ALTER TABLE models ADD COLUMN edited   TEXT NOT NULL DEFAULT '[]';
