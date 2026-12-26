-- Владелец таблиц customers, conversations, messages — контекст conversation.
-- Запросы панели фильтруют по tenant_id.

-- name: UpsertCustomer :one
-- Профиль в Telegram мог измениться — обновляем его при каждом сообщении.
INSERT INTO customers (tenant_id, tg_user_id, username, first_name, last_name)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (tenant_id, tg_user_id) DO UPDATE
SET username   = EXCLUDED.username,
    first_name = EXCLUDED.first_name,
    last_name  = EXCLUDED.last_name
RETURNING *;

-- name: LockOpenConversation :one
-- Незакрытый диалог клиента с ботом; строка блокируется до конца транзакции,
-- чтобы сообщения одного диалога обрабатывались по очереди.
SELECT c.*, cu.tg_user_id AS chat_id
FROM conversations c
JOIN customers cu ON cu.id = c.customer_id
WHERE c.tenant_id = $1 AND c.bot_id = $2 AND c.customer_id = $3 AND c.status <> 'closed'
FOR UPDATE OF c;

-- name: InsertConversation :execrows
-- Гонку двух первых сообщений решает частичный уникальный индекс
-- conversations_one_open_idx: проигравший ничего не вставит и перечитает диалог.
INSERT INTO conversations (tenant_id, bot_id, customer_id)
VALUES ($1, $2, $3)
ON CONFLICT (bot_id, customer_id) WHERE status <> 'closed' DO NOTHING;

-- name: GetConversation :one
SELECT c.*, cu.tg_user_id AS chat_id
FROM conversations c
JOIN customers cu ON cu.id = c.customer_id
WHERE c.tenant_id = $1 AND c.id = $2;

-- name: InsertMessage :one
-- Повтор того же сообщения Telegram (messages_tg_message_idx) ничего не
-- вставляет и не возвращает строк.
INSERT INTO messages (conversation_id, sender, user_id, text, tg_message_id, created_at, sources, attachment)
SELECT c.id, sqlc.arg(sender)::text, sqlc.narg(user_id)::uuid, sqlc.arg(body)::text,
       sqlc.narg(tg_message_id)::bigint, sqlc.arg(sent_at)::timestamptz,
       sqlc.narg(sources)::jsonb, sqlc.arg(attachment)::boolean
FROM conversations c WHERE c.tenant_id = sqlc.arg(tenant_id) AND c.id = sqlc.arg(conversation_id)
ON CONFLICT (conversation_id, tg_message_id) WHERE tg_message_id IS NOT NULL DO NOTHING
RETURNING *;

-- name: TouchConversation :exec
UPDATE conversations
SET last_message_at = GREATEST(last_message_at, $3)
WHERE tenant_id = $1 AND id = $2;

-- name: GetMessage :one
SELECT m.* FROM messages m
JOIN conversations c ON c.id = m.conversation_id
WHERE c.tenant_id = $1 AND m.conversation_id = $2 AND m.id = $3;

-- name: ReceiveTelegramMessage :execrows
INSERT INTO received_telegram_messages (bot_id, chat_id, message_id)
SELECT id, sqlc.arg(chat_id)::bigint, sqlc.arg(message_id)::bigint
FROM bots WHERE tenant_id = sqlc.arg(tenant_id) AND id = sqlc.arg(bot_id) AND is_active
ON CONFLICT DO NOTHING;

-- name: LockConversation :one
SELECT c.*, cu.tg_user_id AS chat_id
FROM conversations c JOIN customers cu ON cu.id = c.customer_id
WHERE c.tenant_id = $1 AND c.id = $2
FOR UPDATE OF c;

-- name: ListConversations :many
SELECT c.*, cu.tg_user_id AS chat_id, cu.username, cu.first_name, cu.last_name
FROM conversations c JOIN customers cu ON cu.id = c.customer_id AND cu.tenant_id = c.tenant_id
WHERE c.tenant_id = sqlc.arg(tenant_id)
  AND (sqlc.arg(status)::text = '' OR c.status = sqlc.arg(status))
  AND (sqlc.narg(bot_id)::uuid IS NULL OR c.bot_id = sqlc.narg(bot_id))
  AND (sqlc.arg(search)::text = '' OR strpos(closer_lower(concat_ws(' ', cu.first_name, cu.last_name,
      cu.username, cu.tg_user_id::text)), closer_lower(sqlc.arg(search))) > 0
      OR EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id
                 AND strpos(closer_lower(m.text), closer_lower(sqlc.arg(search))) > 0))
ORDER BY c.last_message_at DESC, c.id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: ListMessages :many
SELECT m.id,m.conversation_id,m.sender,m.user_id,m.text,m.tg_message_id,
 (SELECT jsonb_agg(CASE WHEN d.id IS NULL THEN jsonb_build_object('title','Версия недоступна') ELSE src END ORDER BY ord)
 FROM jsonb_array_elements(nullif(m.sources,'null'::jsonb)) WITH ORDINALITY x(src,ord)
 LEFT JOIN documents d ON d.id=(src->>'document_id')::uuid AND d.tenant_id=c.tenant_id AND d.telegram_bot_id IS NULL
 AND team_document_visible(c.tenant_id,c.bot_id,d.id))::jsonb AS sources,m.created_at,m.attachment
 FROM messages m
JOIN conversations c ON c.id = m.conversation_id
WHERE c.tenant_id = sqlc.arg(tenant_id) AND m.conversation_id = sqlc.arg(conversation_id)
  AND (sqlc.arg(before_id)::bigint = 0 OR m.id < sqlc.arg(before_id))
ORDER BY m.id DESC LIMIT sqlc.arg(page_size);

-- name: CountConversationsByStatus :many
SELECT status, count(*)::bigint AS total
FROM conversations
WHERE tenant_id = sqlc.arg(tenant_id)
  AND (sqlc.narg(bot_id)::uuid IS NULL OR bot_id = sqlc.narg(bot_id))
GROUP BY status;

-- name: TakeConversation :execrows
UPDATE conversations SET status = 'operator', assigned_user_id = sqlc.arg(operator_id)
WHERE tenant_id = sqlc.arg(tenant_id) AND id = sqlc.arg(id) AND status IN ('bot', 'waiting_operator');

-- name: SetConversationStatus :execrows
UPDATE conversations
SET status = sqlc.arg(next_status), assigned_user_id = NULL,
    closed_at = CASE WHEN sqlc.arg(next_status) = 'closed' THEN sqlc.arg(changed_at)::timestamptz ELSE NULL END
WHERE tenant_id = sqlc.arg(tenant_id) AND id = sqlc.arg(id) AND status = sqlc.arg(old_status);

-- name: ListInactiveConversations :many
SELECT c.tenant_id, c.id FROM conversations c
JOIN customers cu ON cu.id = c.customer_id
WHERE c.status NOT IN ('closed', 'waiting_operator') AND c.last_message_at < $1 AND cu.tg_user_id > 0
  AND NOT EXISTS (SELECT 1 FROM return_requests r WHERE r.conversation_id = c.id AND r.step = 'submitted')
ORDER BY c.last_message_at LIMIT 100;
