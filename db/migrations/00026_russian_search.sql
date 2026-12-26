-- +goose Up
-- PostgreSQL with LC_CTYPE=C folds only ASCII. Keep the existing locale's
-- behaviour for other alphabets and map the missing Russian capitals.
CREATE FUNCTION closer_lower(text) RETURNS text
LANGUAGE SQL IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT CASE WHEN lower('Я') = 'я' THEN lower($1)
                ELSE translate(lower($1),
                    'АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯ',
                    'абвгдеёжзийклмнопрстуфхцчшщъыьэюя') END
$$;

-- Only recompute on installations with case-sensitive Russian vectors.
-- No rewrite of the chunks table, including during upgrades from v25.
CREATE FUNCTION closer_terms(text, tsvector) RETURNS tsvector
LANGUAGE SQL IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN lower('Я') = 'я' THEN $2
                ELSE to_tsvector('russian', closer_lower($1)) END
$$;

-- +goose Down
DROP FUNCTION closer_terms(text, tsvector);
DROP FUNCTION closer_lower(text);
