-- input/output prices now hold the price actually charged (after DeepInfra's
-- current discount); discount is the fraction off the list price (0.51 = 51%).
ALTER TABLE models ADD COLUMN discount REAL NOT NULL DEFAULT 0;
ALTER TABLE models ADD COLUMN cached_input_cents_per_mtok REAL NOT NULL DEFAULT 0;
