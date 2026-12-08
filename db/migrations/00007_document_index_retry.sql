-- +goose Up
ALTER TABLE documents ADD COLUMN index_retryable boolean NOT NULL DEFAULT false;
UPDATE documents SET index_retryable = true
WHERE status = 'failed' AND error IN (
    'не удалось завершить индексацию',
    'модель эмбеддингов изменилась, загрузите файл повторно'
);

-- +goose Down
ALTER TABLE documents DROP COLUMN index_retryable;
