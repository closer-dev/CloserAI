-- +goose Up
-- No row means the existing shared team library. An empty document array
-- explicitly grants nothing. Writes validate all IDs in the same transaction.
CREATE TABLE bot_knowledge (
 bot_id uuid PRIMARY KEY, tenant_id uuid NOT NULL,
 FOREIGN KEY (tenant_id,bot_id) REFERENCES bots(tenant_id,id) ON DELETE CASCADE,
 documents uuid[] NOT NULL DEFAULT '{}'
);
CREATE INDEX bot_knowledge_tenant ON bot_knowledge(tenant_id);

-- +goose StatementBegin
CREATE FUNCTION team_document_visible(company uuid, audience uuid, doc uuid) RETURNS boolean
 LANGUAGE sql STABLE AS $$
 SELECT audience IS NULL OR EXISTS (
   SELECT FROM bots b LEFT JOIN bot_knowledge k ON k.bot_id=b.id
   WHERE b.tenant_id=company AND b.id=audience AND (k.bot_id IS NULL OR doc=ANY(k.documents))
 )
$$;
-- +goose StatementEnd
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Do not widen access by removing bot knowledge scopes'; END $$;
-- +goose StatementEnd
