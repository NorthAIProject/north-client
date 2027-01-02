-- name: CreateConversation :one
INSERT INTO conversations (user_id, title, kind)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetConversation :one
-- Scoped by user_id, not just id. Authorisation belongs in the query: a handler
-- that forgets to check ownership then returns nothing rather than someone
-- else's conversation.
SELECT * FROM conversations
WHERE id = $1 AND user_id = $2;

-- name: ListConversations :many
SELECT * FROM conversations
WHERE user_id = $1
ORDER BY updated_at DESC
LIMIT $2 OFFSET $3;

-- name: SearchConversations :many
-- The coach's list: threads with something in them, newest first, each with
-- the last thing anybody said. query is already escaped for LIKE.
--
-- Keyset rather than offset: the newest thread moves to the top whenever a
-- reply lands, which would shift every later page by one.
SELECT sqlc.embed(c), COALESCE(last.content, '')::text AS last_text
FROM conversations c
LEFT JOIN LATERAL (
    SELECT left(m.content, 400) AS content
    FROM messages m
    WHERE m.conversation_id = c.id AND m.content <> ''
      AND m.tool_calls IS NULL AND m.tool_results IS NULL
    ORDER BY m.created_at DESC, m.id DESC
    LIMIT 1
) last ON true
WHERE c.user_id = @user_id
  AND EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id)
  AND (sqlc.narg('before_at')::timestamptz IS NULL
       OR (c.updated_at, c.id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid))
  AND (@query::text = ''
       OR c.title ILIKE '%' || @query::text || '%'
       OR EXISTS (
           SELECT 1 FROM messages m
           WHERE m.conversation_id = c.id
             AND m.tool_calls IS NULL AND m.tool_results IS NULL
             AND m.content ILIKE '%' || @query::text || '%'))
ORDER BY c.updated_at DESC, c.id DESC
LIMIT @page_size::int;

-- name: RenameConversation :one
-- A name is not activity: updated_at orders the list and tells the memory
-- sweep a thread has something new to read, so it stays as it is.
UPDATE conversations
SET title = @title::text
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: NameConversation :exec
-- A generated title, for a thread that still has none: one somebody typed
-- while the model was writing its own wins.
UPDATE conversations
SET title = @title::text
WHERE id = @id AND user_id = @user_id AND COALESCE(title, '') = '';

-- name: SetConversationSummary :exec
UPDATE conversations
SET summary = $2, updated_at = now()
WHERE id = $1;

-- name: TouchConversation :exec
UPDATE conversations
SET updated_at = now()
WHERE id = $1;

-- name: DeleteConversation :exec
DELETE FROM conversations
WHERE id = $1 AND user_id = $2;

-- name: AppendMessage :one
INSERT INTO messages (conversation_id, role, content, parts, usage, model, provider, evidence_refs, tool_calls, tool_results, origin, source_label, provider_state)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING *;

-- name: ListMessages :many
SELECT * FROM messages
WHERE conversation_id = $1
ORDER BY created_at
LIMIT $2;

-- name: RecentMessages :many
-- The tail of a conversation, for the context builder. Selected newest-first so
-- the limit keeps the most recent turns, then reversed in Go into reading
-- order. Ordering oldest-first with a limit would return the beginning of the
-- conversation, which is the opposite of what context needs.
--
-- id breaks ties in created_at, so this and RecentMessagesBefore agree on where
-- a page ends and no row falls between two pages.
SELECT * FROM messages
WHERE conversation_id = $1
ORDER BY created_at DESC, id DESC
LIMIT $2;

-- name: RecentMessagesBefore :many
-- The page older than a given message, newest-first like RecentMessages. A cursor
-- from another conversation matches no anchor and so finds nothing.
SELECT m.*
FROM messages m
JOIN messages anchor ON anchor.id = sqlc.arg(before_id) AND anchor.conversation_id = m.conversation_id
WHERE m.conversation_id = sqlc.arg(conversation_id)
  AND (m.created_at, m.id) < (anchor.created_at, anchor.id)
ORDER BY m.created_at DESC, m.id DESC
LIMIT sqlc.arg(page_size);

-- name: RecentUserMessages :many
-- The user's own recent messages across every conversation, so the coach has
-- continuity even in a brand new one.
SELECT m.*
FROM messages m
JOIN conversations c ON c.id = m.conversation_id
WHERE c.user_id = $1 AND m.role = 'user'
ORDER BY m.created_at DESC
LIMIT $2;

-- name: CountMessages :one
SELECT count(*) FROM messages WHERE conversation_id = $1;

-- name: ConversationsAwaitingExtraction :many
-- Threads that have gone quiet with messages the extractor has never read.
--
-- The coach only enqueues extraction once a conversation reaches four messages,
-- which means a thread that says something worth remembering and then stops at
-- three is never mined at all. This is the other half: whatever went quiet and
-- was never looked at.
--
-- memories_extracted_at older than updated_at means new messages arrived since
-- the last pass, so the thread is worth reading again. Null means never read.
SELECT c.id, c.user_id
FROM conversations c
WHERE c.updated_at < @idle_before::timestamptz
  AND (c.memories_extracted_at IS NULL OR c.memories_extracted_at < c.updated_at)
  AND (SELECT count(*) FROM messages m WHERE m.conversation_id = c.id) >= @min_messages::bigint
ORDER BY c.updated_at
LIMIT @result_limit::int;

-- name: MarkConversationExtracted :exec
-- Records that extraction ran, not that it found anything. A thread with
-- nothing worth remembering must not be re-read on every sweep forever.
UPDATE conversations
SET memories_extracted_at = now()
WHERE id = $1;

-- name: SetConversationContextSummary :exec
-- The rolling compaction, plus the watermark saying how far it reaches. Both
-- move together: a summary whose watermark did not advance would be folded in
-- again on the next pass, and a watermark without the text it describes would
-- silently drop those turns from context forever.
UPDATE conversations
SET context_summary = $2,
    context_summary_through = $3
WHERE id = $1;

-- name: MessagesBefore :many
-- The turns at or before a point in time, oldest first.
--
-- This is what the summariser folds in: everything the tail no longer carries.
SELECT * FROM messages
WHERE conversation_id = $1
  AND created_at <= $2
ORDER BY created_at
LIMIT $3;

-- name: MessagesBetween :many
-- The turns written since the last summarising pass, oldest first.
--
-- after is exclusive so a message exactly on the watermark is not folded in
-- twice. Bounded above by through for the same reason the summary is: the tail
-- still carries anything newer, and summarising a turn the model can already
-- read verbatim wastes tokens on both ends.
SELECT * FROM messages
WHERE conversation_id = $1
  AND created_at > @after::timestamptz
  AND created_at <= @through::timestamptz
ORDER BY created_at
LIMIT @result_limit::int;

-- name: ConversationsAwaitingSummary :many
-- Threads long enough to have lost turns off the end of the context window,
-- whose summary has not caught up.
--
-- The comparison is against the count of messages the summary does not yet
-- cover: a thread is worth summarising when more than @keep_recent turns sit
-- beyond the watermark, because those are the ones about to fall out of, or
-- already outside, what the model can see.
SELECT c.id, c.user_id
FROM conversations c
WHERE (
        SELECT count(*)
        FROM messages m
        WHERE m.conversation_id = c.id
          AND (c.context_summary_through IS NULL OR m.created_at > c.context_summary_through)
      ) > @keep_recent::bigint
ORDER BY c.updated_at
LIMIT @result_limit::int;

-- name: ConversationOwner :one
-- Who owns a thread. For background jobs, which have a conversation id and no
-- user to check it against.
SELECT user_id FROM conversations WHERE id = $1;

-- name: SetMessageHelpful :one
-- Records whether a reply helped.
--
-- The ownership check runs through the conversation, because messages carry no
-- user_id of their own. Doing it in the statement rather than as a prior SELECT
-- means there is no window between the check and the write, and no code path
-- that can forget the check — a message id is guessable enough that "somebody
-- else's thread" has to be impossible rather than merely unlikely.
--
-- Only the coach's own turns can be rated. Rating your own message is
-- meaningless, and allowing it would put noise in the one labelled column the
-- product has.
UPDATE messages m
SET helpful = sqlc.narg('helpful')::boolean
WHERE m.id = @message_id
  AND m.role = 'model'
  AND EXISTS (
      SELECT 1 FROM conversations c
      WHERE c.id = m.conversation_id
        AND c.user_id = @user_id
  )
RETURNING m.*;

-- name: UserMessagesBetween :many
-- Every message this person exchanged in a window, newest last.
--
-- Rows rather than a per-day aggregate because the reader's timezone decides
-- which day a message belongs to, and the Go side already knows it. Grouping
-- by date here would need the zone passed down and would still be wrong at the
-- hour grain a single-day range asks for.
--
-- Bounded, because a year of a heavy conversation is not a page. The caller
-- reports the truncation rather than quietly charting a partial window.
SELECT m.created_at, m.role, m.helpful
FROM messages m
JOIN conversations c ON c.id = m.conversation_id
WHERE c.user_id = @user_id
  AND m.created_at >= @from_time
  AND m.created_at < @to_time
ORDER BY m.created_at
LIMIT @result_limit::int;
