-- name: AddDocument :one
INSERT INTO documents (tenant_id, title, source_type, filename, original, embed_model)
VALUES ($1, $2, 'file', $3, $4, $5)
RETURNING id, title, filename, status, error, created_at, updated_at;

-- name: ListDocuments :many
SELECT d.id, d.title, d.filename, d.status, d.error, d.created_at, d.updated_at, d.published, d.index_retryable,
       (SELECT count(*) FROM chunks c WHERE c.document_id = d.id AND c.tenant_id = d.tenant_id)::bigint AS chunks
FROM documents d WHERE d.tenant_id = $1 AND d.telegram_bot_id IS NULL AND d.revision_state='active' ORDER BY d.created_at DESC, d.id;

-- name: RetryDocument :execrows
UPDATE documents SET status = 'pending', error = NULL, index_retryable = false,
    embed_model = $3, updated_at = now()
WHERE tenant_id = $1 AND id = $2 AND telegram_bot_id IS NULL AND status = 'failed' AND index_retryable;

-- name: DeleteDocument :execrows
DELETE FROM documents WHERE tenant_id = $1 AND id = $2 AND telegram_bot_id IS NULL;

-- name: StartIndexing :one
UPDATE documents SET status = 'indexing', updated_at = now(), error = NULL, index_retryable = false
WHERE tenant_id = $1 AND id = $2 AND status IN ('pending', 'indexing')
RETURNING filename, original, embed_model;

-- name: FinishIndexing :execrows
UPDATE documents SET status = 'ready', updated_at = now(), error = NULL
WHERE tenant_id = $1 AND id = $2 AND status = 'indexing';

-- name: FailIndexing :exec
UPDATE documents SET status = 'failed', updated_at = now(), error = $3, index_retryable = $4
WHERE tenant_id = $1 AND id = $2 AND status = 'indexing';

-- name: WaitForIndexRetry :exec
UPDATE documents SET status = 'pending', updated_at = now(), error = $3
WHERE tenant_id = $1 AND id = $2 AND status = 'indexing';

-- name: AddChunk :exec
INSERT INTO chunks (tenant_id, document_id, chunk_index, content, embedding, section)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: SearchChunks :many
WITH eligible AS MATERIALIZED (
    SELECT c.id, c.document_id, d.title, c.section, c.content, c.chunk_index,
           closer_terms(c.content, c.tsv) AS tsv,
           (1 - (c.embedding <=> sqlc.arg(query_embedding)::vector))::double precision AS similarity
    FROM chunks c
    JOIN documents d ON d.id = c.document_id AND d.tenant_id = c.tenant_id
    WHERE c.tenant_id = sqlc.arg(tenant_id) AND (
        (d.revision_state='active' AND NOT EXISTS (SELECT FROM support_policy_drafts rev WHERE rev.id=sqlc.narg(preview_document)::uuid AND rev.base_id=d.id))
        OR (d.revision_state='draft' AND d.id=sqlc.narg(preview_document)::uuid)
      ) AND d.status = 'ready' AND d.embed_model = sqlc.arg(embed_model)
      AND team_document_visible(d.tenant_id,sqlc.narg(audience)::uuid,
          CASE WHEN d.revision_state='draft' THEN (SELECT base_id FROM support_policy_drafts p WHERE p.id=d.id) ELSE d.id END)
      AND (d.revision_state<>'draft' OR EXISTS (SELECT FROM support_policy_drafts p JOIN documents base ON base.id=p.base_id
           WHERE p.id=d.id AND p.bot_id=sqlc.narg(audience)::uuid AND base.revision_state='active' AND base.tenant_id=d.tenant_id))
      AND CASE sqlc.arg(access)::text
          WHEN 'team' THEN d.telegram_bot_id IS NULL
          WHEN 'published' THEN d.telegram_bot_id IS NULL AND d.published
          WHEN 'personal' THEN d.telegram_bot_id = sqlc.narg(bot_id)::uuid
                               AND d.telegram_user_id = sqlc.arg(user_id)::bigint
          ELSE FALSE
      END
), vector_top AS (
    SELECT id, row_number() OVER (ORDER BY similarity DESC, id) AS position
    FROM eligible ORDER BY similarity DESC, id LIMIT 5
), keyword_top AS (
    SELECT id, row_number() OVER (ORDER BY ts_rank_cd(tsv, websearch_to_tsquery('russian', closer_lower(sqlc.arg(question)::text))) DESC, id) AS position
    FROM eligible WHERE tsv @@ websearch_to_tsquery('russian', closer_lower(sqlc.arg(question)::text))
    ORDER BY ts_rank_cd(tsv, websearch_to_tsquery('russian', closer_lower(sqlc.arg(question)::text))) DESC, id LIMIT 5
), contributions AS (
    SELECT id, 1.0/(60+position) AS score FROM vector_top
    UNION ALL SELECT id, 1.0/(60+position) AS score FROM keyword_top
), ranked AS (
    SELECT id, sum(score)::double precision AS rrf_score FROM contributions GROUP BY id
)
SELECT e.id, e.document_id, e.title, e.section, e.content, e.chunk_index, e.similarity, r.rrf_score
FROM ranked r JOIN eligible e ON e.id = r.id
ORDER BY r.rrf_score DESC, e.similarity DESC, e.id;

-- name: SetDocumentPublication :execrows
UPDATE documents SET published = $3, updated_at = now()
WHERE tenant_id = $1 AND id = $2 AND telegram_bot_id IS NULL AND revision_state='active';

-- name: FindTelegramDocument :one
SELECT id, title, filename, status, error, created_at, updated_at
FROM documents
WHERE tenant_id = $1 AND telegram_bot_id = sqlc.arg(bot_id)::uuid
    AND telegram_user_id = sqlc.arg(user_id)::bigint AND telegram_message_id = sqlc.arg(message_id)::bigint;

-- name: AddTelegramDocument :one
INSERT INTO documents
    (tenant_id, title, source_type, filename, original, embed_model, telegram_bot_id, telegram_user_id, telegram_message_id)
VALUES ($1, $2, 'file', $2, $3, $4, sqlc.arg(bot_id)::uuid, sqlc.arg(user_id)::bigint, sqlc.arg(message_id)::bigint)
RETURNING id, title, filename, status, error, created_at, updated_at;

-- name: TelegramDocumentUsage :one
SELECT count(*)::bigint AS total,
       COALESCE(sum(octet_length(original)) FILTER (WHERE telegram_user_id = sqlc.arg(user_id)::bigint), 0)::bigint AS user_bytes,
       count(*) FILTER (WHERE telegram_user_id = sqlc.arg(user_id)::bigint)::bigint AS user_files
FROM documents WHERE tenant_id = sqlc.arg(tenant_id) AND telegram_bot_id = sqlc.arg(bot_id)::uuid;

-- name: ListTelegramDocuments :many
SELECT d.id, d.title, d.filename, d.status, d.error, d.created_at, d.updated_at,
       (SELECT count(*) FROM chunks c WHERE c.document_id = d.id AND c.tenant_id = d.tenant_id)::bigint AS chunks
FROM documents d
WHERE d.tenant_id = $1 AND d.telegram_bot_id = sqlc.arg(bot_id)::uuid AND d.telegram_user_id = sqlc.arg(user_id)::bigint
ORDER BY d.created_at DESC, d.id;

-- name: DeleteTelegramDocument :execrows
DELETE FROM documents WHERE tenant_id = $1 AND id = $2
    AND telegram_bot_id = sqlc.arg(bot_id)::uuid AND telegram_user_id = sqlc.arg(user_id)::bigint;

-- name: FindPublishedSnippets :many
WITH query AS (SELECT websearch_to_tsquery('russian', closer_lower(sqlc.arg(question)::text)) AS terms)
SELECT c.id, d.title,
       CASE WHEN char_length(c.content) <= 140 THEN c.content
            ELSE ts_headline('russian', c.content, query.terms,
           'StartSel=[[, StopSel=]], MaxFragments=2, MinWords=18, MaxWords=42') END::text AS excerpt
FROM chunks c
JOIN documents d ON d.id = c.document_id AND d.tenant_id = c.tenant_id
CROSS JOIN query
WHERE c.tenant_id = sqlc.arg(tenant_id) AND d.telegram_bot_id IS NULL AND d.published AND d.revision_state='active' AND d.status = 'ready'
  AND team_document_visible(d.tenant_id,sqlc.arg(audience)::uuid,d.id) AND closer_terms(c.content, c.tsv) @@ query.terms
ORDER BY ts_rank_cd(closer_terms(c.content, c.tsv), query.terms) DESC, c.id LIMIT 3;
