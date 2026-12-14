-- +goose Up
ALTER TABLE support_rechecks
 ADD COLUMN expected text,
 ADD COLUMN reviewed_by uuid REFERENCES users ON DELETE SET NULL,
 ADD COLUMN reviewed_at timestamptz;
CREATE INDEX support_episodes_repeat ON support_episodes(bot_id,topic,opened) WHERE topic IS NOT NULL;
CREATE INDEX support_reviews_period ON support_reviews(created_at DESC,message_id);
CREATE INDEX support_controls_topic ON support_controls(topic_id);
-- A change in the expected answer invalidates its previous verdict.
-- +goose StatementBegin
CREATE FUNCTION reset_control_verdict() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.expected IS DISTINCT FROM OLD.expected OR NEW.topic_id IS DISTINCT FROM OLD.topic_id THEN
  UPDATE support_gap_topics SET fixed_at=NULL WHERE id IN (OLD.topic_id,NEW.topic_id);
 END IF;
 RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER control_changed AFTER UPDATE ON support_controls FOR EACH ROW EXECUTE FUNCTION reset_control_verdict();
-- +goose Down
DROP TRIGGER control_changed ON support_controls;
DROP FUNCTION reset_control_verdict();
DROP INDEX support_controls_topic, support_reviews_period, support_episodes_repeat;
ALTER TABLE support_rechecks DROP COLUMN expected, DROP COLUMN reviewed_by, DROP COLUMN reviewed_at;
