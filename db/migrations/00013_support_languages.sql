-- +goose Up
CREATE TABLE support_voice_drafts (
    conversation_id uuid PRIMARY KEY REFERENCES conversations ON DELETE CASCADE,
    transcript text NOT NULL, editing boolean NOT NULL DEFAULT false
);
CREATE TABLE support_language (
    conversation_id uuid PRIMARY KEY REFERENCES conversations ON DELETE CASCADE,
    language text NOT NULL
);
CREATE TABLE support_translations (
    message_id bigint PRIMARY KEY REFERENCES messages ON DELETE CASCADE,
    language text NOT NULL, translated text
);
-- +goose Down
DROP TABLE support_translations,support_language,support_voice_drafts;
