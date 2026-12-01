-- +goose Up
-- content_hash позволяет пропустить неизменённый документ, revision защищает от
-- параллельной перезаписи, а extracted_text нужен для проверки исходных позиций чанков.
-- Пустой embed_model у старых документов исключит их из поиска до переиндексации.
ALTER TABLE documents
    ADD COLUMN content_hash text NOT NULL DEFAULT '',
    ADD COLUMN embed_model text NOT NULL DEFAULT '',
    ADD COLUMN pipeline_version text NOT NULL DEFAULT '',
    ADD COLUMN revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN extracted_text text NOT NULL DEFAULT '',
    ADD CONSTRAINT documents_tenant_id_id_key UNIQUE (tenant_id, id);

-- Составной ключ запрещает привязать чанк компании A к документу компании B.
-- Старые некорректные строки останавливают миграцию: их нельзя исправлять молча.
ALTER TABLE chunks
    ADD COLUMN section text NOT NULL DEFAULT '',
    ADD COLUMN start_rune integer NOT NULL DEFAULT 0,
    ADD COLUMN end_rune integer NOT NULL DEFAULT 0,
    ADD CONSTRAINT chunks_offsets_check CHECK (start_rune >= 0 AND end_rune >= start_rune),
    ADD CONSTRAINT chunks_document_position_key UNIQUE (document_id, chunk_index),
    ADD CONSTRAINT chunks_tenant_document_fk FOREIGN KEY (tenant_id, document_id)
        REFERENCES documents (tenant_id, id) ON DELETE CASCADE;
-- Ускоряет выборку и удаление чанков конкретного документа в заданной компании.
CREATE INDEX chunks_tenant_document_idx ON chunks (tenant_id, document_id);

-- +goose Down
-- Сначала убираются ссылки и поля чанков, затем поля документа, от которых они зависели.
-- Откат удаляет добавленные метаданные: применять его нужно осознанно.
DROP INDEX chunks_tenant_document_idx;
ALTER TABLE chunks DROP CONSTRAINT chunks_tenant_document_fk,
    DROP CONSTRAINT chunks_document_position_key, DROP CONSTRAINT chunks_offsets_check,
    DROP COLUMN section, DROP COLUMN start_rune, DROP COLUMN end_rune;
ALTER TABLE documents DROP CONSTRAINT documents_tenant_id_id_key,
    DROP COLUMN content_hash, DROP COLUMN embed_model, DROP COLUMN pipeline_version,
    DROP COLUMN revision, DROP COLUMN extracted_text;
