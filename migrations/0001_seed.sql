CREATE TABLE prices (
    id          BIGSERIAL PRIMARY KEY,
    sku         TEXT NOT NULL,
    region      TEXT NOT NULL,
    cents       INT  NOT NULL,
    valid_from  TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO prices (sku, region, cents)
SELECT 'SKU-' || lpad(g::text, 7, '0'),
       (ARRAY['us','eu','apac'])[1+(g % 3)],
       (random()*10000)::int
FROM generate_series(1, 2000000) g;
ANALYZE prices;
-- INTENTIONALLY NO INDEX ON (sku) — this is the bug.
