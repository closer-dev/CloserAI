-- +goose Up
CREATE TABLE support_calendars (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    code text NOT NULL, title text NOT NULL, zone text NOT NULL,
    UNIQUE (bot_id, code)
);
CREATE TABLE support_slots (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    calendar_id uuid NOT NULL REFERENCES support_calendars ON DELETE CASCADE,
    starts_at timestamptz NOT NULL, available boolean NOT NULL,
    UNIQUE (calendar_id, starts_at)
);
CREATE TABLE support_waiters (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    calendar_id uuid NOT NULL REFERENCES support_calendars ON DELETE CASCADE,
    customer_id uuid NOT NULL REFERENCES customers ON DELETE CASCADE,
    after_minute int NOT NULL CHECK (after_minute BETWEEN 0 AND 1439),
    opened_at timestamptz NOT NULL DEFAULT now(), active boolean NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX support_one_waiter ON support_waiters(calendar_id,customer_id) WHERE active;
CREATE INDEX support_waiter_queue ON support_waiters(calendar_id,opened_at) WHERE active;
CREATE TABLE support_offers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slot_id uuid NOT NULL REFERENCES support_slots ON DELETE CASCADE,
    waiter_id uuid NOT NULL REFERENCES support_waiters ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    state text NOT NULL CHECK (state IN ('offered','booked','expired','declined','cancelled')),
    UNIQUE (slot_id,waiter_id)
);
CREATE UNIQUE INDEX support_one_booking ON support_offers(slot_id) WHERE state IN ('offered','booked');
CREATE UNIQUE INDEX support_one_offer ON support_offers(waiter_id) WHERE state IN ('offered','booked');
CREATE TABLE support_notices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    bot_id uuid NOT NULL REFERENCES bots ON DELETE CASCADE,
    chat_id bigint NOT NULL, topic text NOT NULL, event_key text NOT NULL,
    body text NOT NULL, buttons jsonb NOT NULL DEFAULT '[]', delivered_at timestamptz,
    UNIQUE(bot_id, chat_id, topic, event_key)
);

-- +goose Down
DROP TABLE support_notices, support_offers, support_waiters, support_slots, support_calendars;
