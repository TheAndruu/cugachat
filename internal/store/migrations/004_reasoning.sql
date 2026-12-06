-- How a model's reasoning can be controlled: NULL = not yet decided (filled
-- from provider tags on sync), '' = no control, 'effort' = low/medium/high
-- only, 'toggle' = can also be turned off. Admins may override it.
ALTER TABLE models ADD COLUMN reasoning TEXT;
-- The reasoning effort last picked in a chat ('' = model default).
ALTER TABLE conversations ADD COLUMN reasoning_effort TEXT NOT NULL DEFAULT '';
