-- name: CurrentReturn :one
SELECT r.number, r.step, r.order_number, r.reason, c.status, r.stage FROM return_requests r
JOIN conversations c ON c.id = r.conversation_id
WHERE c.tenant_id = $1 AND c.id = $2;

-- name: LastSubmittedReturn :one
SELECT r.number, r.step, r.order_number, r.reason, c.status, r.stage FROM return_requests r
JOIN conversations c ON c.id = r.conversation_id
WHERE c.tenant_id = $1 AND c.bot_id = $2 AND c.customer_id = $3 AND r.step = 'submitted'
ORDER BY r.number DESC LIMIT 1;

-- name: CreateReturn :execrows
INSERT INTO return_requests (conversation_id, step)
SELECT c.id, 'order' FROM conversations c WHERE c.tenant_id = $1 AND c.id = $2;

-- name: UpdateReturn :execrows
UPDATE return_requests r SET step = sqlc.arg(step), order_number = sqlc.arg(order_number), reason = sqlc.arg(reason)
FROM conversations c WHERE r.conversation_id = c.id AND c.tenant_id = sqlc.arg(tenant_id)
    AND c.id = sqlc.arg(conversation_id) AND r.number = sqlc.arg(number) AND r.step <> 'submitted';

-- name: DropReturnDraft :exec
DELETE FROM return_requests r USING conversations c
WHERE r.conversation_id = c.id AND c.tenant_id = $1 AND c.id = $2 AND r.step <> 'submitted';

-- name: SaveReturnPrompt :exec
INSERT INTO return_prompts (conversation_id, message_id, body, keyboard)
SELECT c.id, m.id, sqlc.arg(body)::text, sqlc.arg(keyboard)::text
FROM conversations c JOIN messages m ON m.conversation_id = c.id
WHERE c.tenant_id = sqlc.arg(tenant_id) AND c.id = sqlc.arg(conversation_id) AND m.id = sqlc.arg(message_id)
ON CONFLICT (conversation_id) DO UPDATE SET message_id = EXCLUDED.message_id,
    body = EXCLUDED.body, keyboard = EXCLUDED.keyboard, delivered = false;

-- name: CurrentReturnPrompt :one
SELECT p.message_id, COALESCE(m.tg_message_id, 0)::bigint AS telegram_id, p.body, p.keyboard, p.delivered FROM return_prompts p
JOIN messages m ON m.id = p.message_id
JOIN conversations c ON c.id = p.conversation_id WHERE c.tenant_id = $1 AND c.id = $2;

-- name: MarkReturnPromptDelivered :exec
UPDATE return_prompts p SET delivered = true FROM conversations c
WHERE c.id = p.conversation_id AND c.tenant_id = $1 AND c.id = $2 AND p.message_id = $3;
