-- +goose Up
ALTER TABLE documents
    ADD COLUMN filename text NOT NULL DEFAULT '',
    ADD COLUMN original bytea,
    ADD COLUMN embed_model text NOT NULL DEFAULT '',
    ADD CONSTRAINT documents_tenant_id_id_key UNIQUE (tenant_id, id);
ALTER TABLE chunks
    ADD COLUMN section text NOT NULL DEFAULT '',
    ADD CONSTRAINT chunks_document_position_key UNIQUE (document_id, chunk_index),
    ADD CONSTRAINT chunks_tenant_document_fk FOREIGN KEY (tenant_id, document_id)
        REFERENCES documents (tenant_id, id) ON DELETE CASCADE;
CREATE INDEX chunks_tenant_document_idx ON chunks (tenant_id, document_id);

-- +goose Down
DROP INDEX chunks_tenant_document_idx;
ALTER TABLE chunks DROP CONSTRAINT chunks_tenant_document_fk,
    DROP CONSTRAINT chunks_document_position_key, DROP COLUMN section;
ALTER TABLE documents DROP CONSTRAINT documents_tenant_id_id_key,
    DROP COLUMN embed_model, DROP COLUMN original, DROP COLUMN filename;
