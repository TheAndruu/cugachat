-- OpenAI-compatible servers the admin added (Ollama, llama.cpp, OpenRouter…).
-- Their optional API key is in the providers table, like any provider's. A
-- removed one keeps its row, so past usage still shows its name.
CREATE TABLE custom_providers (
  id         TEXT    PRIMARY KEY,  -- 'custom-<random>'
  name       TEXT    NOT NULL,
  base_url   TEXT    NOT NULL,     -- up to and including /v1
  created_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX custom_providers_name ON custom_providers(name COLLATE NOCASE) WHERE deleted_at IS NULL;

-- 1 = the admin typed this model's name, so a sync that doesn't list it
-- leaves it alone.
ALTER TABLE models ADD COLUMN manual INTEGER NOT NULL DEFAULT 0;

-- Two providers can offer a model with the same name. Until now there was
-- only one provider.
ALTER TABLE messages ADD COLUMN provider TEXT NOT NULL DEFAULT '';
UPDATE messages SET provider = 'deepinfra' WHERE model_name != '';
ALTER TABLE usage ADD COLUMN provider TEXT NOT NULL DEFAULT '';
UPDATE usage SET provider = 'deepinfra';
