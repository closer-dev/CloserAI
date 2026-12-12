-- +goose Up
CREATE TABLE return_requests (
    number bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id uuid NOT NULL UNIQUE REFERENCES conversations(id) ON DELETE CASCADE,
    step text NOT NULL CHECK (step IN ('order', 'reason', 'review', 'submitted')),
    order_number text NOT NULL DEFAULT '' CHECK (char_length(order_number) <= 64),
    reason text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 600),
    CHECK (step NOT IN ('review', 'submitted') OR (order_number <> '' AND reason <> ''))
);

-- Keep the latest form prompt with the transaction that changed the form.
-- A delayed reply job can then skip an obsolete or already delivered keyboard.
CREATE TABLE return_prompts (
    conversation_id uuid PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
    message_id bigint NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    body text NOT NULL,
    keyboard text NOT NULL,
    delivered boolean NOT NULL DEFAULT false
);

-- +goose Down
DROP TABLE return_prompts;
DROP TABLE return_requests;
