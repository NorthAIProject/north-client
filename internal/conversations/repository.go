package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/FACorreiaa/go-utils/pkg/util"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/NorthAIProject/north-client/internal/ai"
	conversationsdb "github.com/NorthAIProject/north-client/internal/conversations/db"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

type PostgresRepository struct {
	q *conversationsdb.Queries
}

var _ Repository = (*PostgresRepository)(nil)

func NewRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{q: conversationsdb.New(pool)}
}

func (r *PostgresRepository) Create(ctx context.Context, userID uuid.UUID, title, kind string) (Conversation, error) {
	row, err := r.q.CreateConversation(ctx, conversationsdb.CreateConversationParams{
		UserID: userID,
		Title:  nilIfEmpty(title),
		Kind:   kind,
	})
	if err != nil {
		return Conversation{}, apperr.Wrap(err, "create conversation")
	}
	return conversationFromDB(row), nil
}

// Get returns a conversation the user owns.
//
// Ownership is part of the query rather than a check the caller performs, so
// there is no path that returns another user's thread.
func (r *PostgresRepository) Get(ctx context.Context, id, userID uuid.UUID) (Conversation, error) {
	row, err := r.q.GetConversation(ctx, conversationsdb.GetConversationParams{ID: id, UserID: userID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Conversation{}, apperr.ErrNotFound
		}
		return Conversation{}, apperr.Wrap(err, "get conversation")
	}
	return conversationFromDB(row), nil
}

func (r *PostgresRepository) List(ctx context.Context, userID uuid.UUID, limit, offset int) ([]Conversation, error) {
	rows, err := r.q.ListConversations(ctx, conversationsdb.ListConversationsParams{
		UserID: userID,
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "list conversations")
	}

	out := make([]Conversation, 0, len(rows))
	for _, row := range rows {
		out = append(out, conversationFromDB(row))
	}
	return out, nil
}

func (r *PostgresRepository) SetSummary(ctx context.Context, id uuid.UUID, summary string) error {
	return apperr.Wrap(r.q.SetConversationSummary(ctx, conversationsdb.SetConversationSummaryParams{
		ID:      id,
		Summary: summary,
	}), "set conversation summary")
}

// SetContextSummary stores the rolling compaction and how far it reaches.
func (r *PostgresRepository) SetContextSummary(ctx context.Context, id uuid.UUID, summary string, through time.Time) error {
	return apperr.Wrap(r.q.SetConversationContextSummary(ctx, conversationsdb.SetConversationContextSummaryParams{
		ID:                    id,
		ContextSummary:        summary,
		ContextSummaryThrough: &through,
	}), "set conversation context summary")
}

// MessagesBetween returns the turns written after a watermark and no later than
// through, oldest first. A zero after means from the beginning of the thread.
func (r *PostgresRepository) MessagesBetween(ctx context.Context, id uuid.UUID, after, through time.Time, limit int) ([]Message, error) {
	rows, err := r.q.MessagesBetween(ctx, conversationsdb.MessagesBetweenParams{
		ConversationID: id,
		After:          after,
		Through:        through,
		ResultLimit:    int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "list messages between")
	}
	return messagesFromDB(rows), nil
}

// AwaitingSummary lists threads with more than keepRecent turns beyond their
// summary watermark — the ones losing history off the end of the window.
func (r *PostgresRepository) AwaitingSummary(ctx context.Context, keepRecent, limit int) ([]Pending, error) {
	rows, err := r.q.ConversationsAwaitingSummary(ctx, conversationsdb.ConversationsAwaitingSummaryParams{
		KeepRecent:  int64(keepRecent),
		ResultLimit: int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "list conversations awaiting summary")
	}

	out := make([]Pending, len(rows))
	for i, row := range rows {
		out[i] = Pending{ID: row.ID, UserID: row.UserID}
	}
	return out, nil
}

// Owner returns the account a thread belongs to.
func (r *PostgresRepository) Owner(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	owner, err := r.q.ConversationOwner(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, apperr.ErrNotFound
		}
		return uuid.Nil, apperr.Wrap(err, "conversation owner")
	}
	return owner, nil
}

func (r *PostgresRepository) Name(ctx context.Context, id, userID uuid.UUID, title string) error {
	err := r.q.NameConversation(ctx, conversationsdb.NameConversationParams{ID: id, UserID: userID, Title: title})
	return apperr.Wrap(err, "name conversation")
}

func (r *PostgresRepository) Rename(ctx context.Context, id, userID uuid.UUID, title string) (Conversation, error) {
	row, err := r.q.RenameConversation(ctx, conversationsdb.RenameConversationParams{ID: id, UserID: userID, Title: title})
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, apperr.ErrNotFound
	}
	if err != nil {
		return Conversation{}, apperr.Wrap(err, "rename conversation")
	}
	return conversationFromDB(row), nil
}

// likeEscaper keeps a typed % or _ from matching anything.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (r *PostgresRepository) Search(ctx context.Context, userID uuid.UUID, query string, before *Cursor, limit int) ([]Listed, error) {
	params := conversationsdb.SearchConversationsParams{
		UserID: userID, Query: likeEscaper.Replace(query), PageSize: int32(limit),
	}
	if before != nil {
		params.BeforeAt, params.BeforeID = &before.At, &before.ID
	}
	rows, err := r.q.SearchConversations(ctx, params)
	if err != nil {
		return nil, apperr.Wrap(err, "search conversations")
	}
	out := make([]Listed, 0, len(rows))
	for _, row := range rows {
		out = append(out, Listed{Conversation: conversationFromDB(row.Conversation), Preview: Preview(row.LastText)})
	}
	return out, nil
}

func (r *PostgresRepository) Touch(ctx context.Context, id uuid.UUID) error {
	return apperr.Wrap(r.q.TouchConversation(ctx, id), "touch conversation")
}

func (r *PostgresRepository) Delete(ctx context.Context, id, userID uuid.UUID) error {
	err := r.q.DeleteConversation(ctx, conversationsdb.DeleteConversationParams{ID: id, UserID: userID})
	return apperr.Wrap(err, "delete conversation")
}

// NewMessage is a turn to append.
type NewMessage struct {
	ConversationID uuid.UUID
	Role           ai.Role
	Content        string
	Parts          []Attachment
	Usage          *ai.Usage
	Model          string
	Provider       string

	// EvidenceRefs are the stored facts this reply was built from. Empty for a
	// user message, and empty for a reply that cited nothing.
	EvidenceRefs []string

	// ToolCalls and ToolResults are set on tool turns; ordinary turns leave
	// both nil and the columns stay null.
	ToolCalls   []ai.ToolCall
	ToolResults []ai.ToolResult

	// ProviderState is the opaque data the provider needs back with ToolCalls;
	// see ai.Message.ProviderState. Nil on every other row.
	ProviderState json.RawMessage

	// Provenance marks a turn nobody asked for. The zero value is a reply.
	Provenance Provenance
}

func (r *PostgresRepository) Append(ctx context.Context, msg NewMessage) (Message, error) {
	parts, err := json.Marshal(orEmpty(msg.Parts))
	if err != nil {
		return Message{}, apperr.Wrap(err, "encode message parts")
	}

	var usage []byte
	if msg.Usage != nil {
		if usage, err = json.Marshal(msg.Usage); err != nil {
			return Message{}, apperr.Wrap(err, "encode token usage")
		}
	}

	// Left nil when there are none, so an ordinary message writes null rather
	// than an empty array — "nothing to do with tools", not "called none".
	var toolCalls, toolResults []byte
	if len(msg.ToolCalls) > 0 {
		if toolCalls, err = json.Marshal(msg.ToolCalls); err != nil {
			return Message{}, apperr.Wrap(err, "encode tool calls")
		}
	}
	if len(msg.ToolResults) > 0 {
		if toolResults, err = json.Marshal(msg.ToolResults); err != nil {
			return Message{}, apperr.Wrap(err, "encode tool results")
		}
	}

	row, err := r.q.AppendMessage(ctx, conversationsdb.AppendMessageParams{
		ConversationID: msg.ConversationID,
		Role:           string(msg.Role),
		Content:        msg.Content,
		Parts:          parts,
		ToolCalls:      toolCalls,
		ToolResults:    toolResults,
		Usage:          usage,
		Model:          nilIfEmpty(msg.Model),
		Provider:       nilIfEmpty(msg.Provider),
		EvidenceRefs:   orEmptyStrings(msg.EvidenceRefs),
		Origin:         string(originOrReply(msg.Provenance.Origin)),
		SourceLabel:    strings.TrimSpace(msg.Provenance.SourceLabel),
		ProviderState:  msg.ProviderState,
	})
	if err != nil {
		return Message{}, apperr.Wrap(err, "append message")
	}

	// Keeps the conversation list ordered by activity rather than creation.
	if err := r.Touch(ctx, msg.ConversationID); err != nil {
		return Message{}, err
	}

	return messageFromDB(row), nil
}

// Messages returns a conversation's history in reading order.
func (r *PostgresRepository) Messages(ctx context.Context, conversationID uuid.UUID, limit int) ([]Message, error) {
	rows, err := r.q.ListMessages(ctx, conversationsdb.ListMessagesParams{
		ConversationID: conversationID,
		Limit:          int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "list messages")
	}
	return messagesFromDB(rows), nil
}

// Recent returns the most recent turns, oldest first.
//
// The query selects newest-first so the limit keeps the end of the conversation;
// the result is reversed here into reading order. Selecting oldest-first with a
// limit would return the beginning, which is the opposite of what context needs.
func (r *PostgresRepository) Recent(ctx context.Context, conversationID uuid.UUID, limit int) ([]Message, error) {
	rows, err := r.q.RecentMessages(ctx, conversationsdb.RecentMessagesParams{
		ConversationID: conversationID,
		Limit:          int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "recent messages")
	}

	slices.Reverse(rows)
	return messagesFromDB(rows), nil
}

// RecentBefore returns the turns just older than a message, oldest first, for
// paging back through a thread with the same order Recent uses.
func (r *PostgresRepository) RecentBefore(ctx context.Context, conversationID, before uuid.UUID, limit int) ([]Message, error) {
	rows, err := r.q.RecentMessagesBefore(ctx, conversationsdb.RecentMessagesBeforeParams{
		ConversationID: conversationID,
		BeforeID:       before,
		PageSize:       int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "recent messages before")
	}

	slices.Reverse(rows)
	return messagesFromDB(rows), nil
}

// RecentUserMessages returns what the user has said lately across every
// conversation, so a brand new thread still has continuity.
func (r *PostgresRepository) RecentUserMessages(ctx context.Context, userID uuid.UUID, limit int) ([]Message, error) {
	rows, err := r.q.RecentUserMessages(ctx, conversationsdb.RecentUserMessagesParams{
		UserID: userID,
		Limit:  int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "recent user messages")
	}

	slices.Reverse(rows)
	return messagesFromDB(rows), nil
}

func (r *PostgresRepository) CountMessages(ctx context.Context, conversationID uuid.UUID) (int, error) {
	n, err := r.q.CountMessages(ctx, conversationID)
	return int(n), apperr.Wrap(err, "count messages")
}

// AwaitingExtraction lists quiet threads the extractor has not read yet.
func (r *PostgresRepository) AwaitingExtraction(ctx context.Context, idleBefore time.Time, minMessages, limit int) ([]Pending, error) {
	rows, err := r.q.ConversationsAwaitingExtraction(ctx, conversationsdb.ConversationsAwaitingExtractionParams{
		IdleBefore:  idleBefore,
		MinMessages: int64(minMessages),
		ResultLimit: int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "list conversations awaiting extraction")
	}

	out := make([]Pending, len(rows))
	for i, row := range rows {
		out[i] = Pending{ID: row.ID, UserID: row.UserID}
	}
	return out, nil
}

// MarkExtracted records that extraction ran over this thread.
func (r *PostgresRepository) MarkExtracted(ctx context.Context, id uuid.UUID) error {
	return apperr.Wrap(r.q.MarkConversationExtracted(ctx, id), "mark conversation extracted")
}

func conversationFromDB(row conversationsdb.Conversation) Conversation {
	c := Conversation{
		ID:                    row.ID,
		UserID:                row.UserID,
		Kind:                  row.Kind,
		Summary:               row.Summary,
		ContextSummary:        row.ContextSummary,
		ContextSummaryThrough: row.ContextSummaryThrough,
		CreatedAt:             row.CreatedAt,
		UpdatedAt:             row.UpdatedAt,
	}
	if c.Kind == "" {
		c.Kind = KindChat
	}
	c.Title = util.Val(row.Title)
	return c
}

func messagesFromDB(rows []conversationsdb.Message) []Message {
	out := make([]Message, 0, len(rows))
	for _, row := range rows {
		out = append(out, messageFromDB(row))
	}
	return out
}

// SetMessageHelpful records whether a coach reply helped, or clears the answer
// when helpful is nil.
//
// Reports false when nothing was updated, which covers all three ways this can
// legitimately miss: the message does not exist, it belongs to somebody else, or
// it is the person's own turn rather than the coach's. The caller turns that
// into a not-found; distinguishing them for the client would confirm that a
// message id exists in an account the caller cannot see.
func (r *PostgresRepository) SetMessageHelpful(ctx context.Context, messageID, userID uuid.UUID, helpful *bool) (Message, bool, error) {
	row, err := r.q.SetMessageHelpful(ctx, conversationsdb.SetMessageHelpfulParams{
		MessageID: messageID,
		UserID:    userID,
		Helpful:   helpful,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, apperr.Wrap(err, "set message helpful")
	}
	return messageFromDB(row), true, nil
}

func messageFromDB(row conversationsdb.Message) Message {
	m := Message{
		ID:             row.ID,
		ConversationID: row.ConversationID,
		Role:           ai.Role(row.Role),
		Content:        row.Content,
		Helpful:        row.Helpful,
		Origin:         Origin(row.Origin),
		SourceLabel:    row.SourceLabel,
		CreatedAt:      row.CreatedAt,
	}

	// Malformed JSON in these columns should not make a conversation
	// unreadable: the text is the message, the metadata is decoration.
	if len(row.Parts) > 0 {
		_ = json.Unmarshal(row.Parts, &m.Parts)
	}
	if len(row.Usage) > 0 {
		var usage ai.Usage
		if json.Unmarshal(row.Usage, &usage) == nil {
			m.Usage = &usage
		}
	}
	m.Model = util.Val(row.Model)
	m.Provider = util.Val(row.Provider)
	m.EvidenceRefs = row.EvidenceRefs

	if len(row.ToolCalls) > 0 {
		_ = json.Unmarshal(row.ToolCalls, &m.ToolCalls)
	}
	if len(row.ToolResults) > 0 {
		_ = json.Unmarshal(row.ToolResults, &m.ToolResults)
	}
	if len(row.ProviderState) > 0 {
		m.ProviderState = json.RawMessage(row.ProviderState)
	}

	return m
}

// orEmptyStrings keeps a nil slice out of the insert.
//
// The column is NOT NULL DEFAULT '{}', and pgx encodes a nil []string as SQL
// NULL rather than as an empty array, which the constraint rejects.
func orEmptyStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// originOrReply writes the column's default explicitly, so a caller that left
// Provenance empty stores exactly what the migration backfilled.
func originOrReply(o Origin) Origin {
	if o == OriginProactive {
		return OriginProactive
	}
	return OriginReply
}

func nilIfEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// orEmpty keeps a nil slice out of the jsonb column, which would encode as
// "null" and then fail to decode into a slice on the way back.
func orEmpty(parts []Attachment) []Attachment {
	if parts == nil {
		return []Attachment{}
	}
	return parts
}

// MessageStat is one message reduced to what an activity chart needs: when it
// happened, who wrote it, and whether the reader marked it useful.
//
// Deliberately not a Message: the engagement charts count turns, and carrying
// the content of a year of conversations through the view layer to count them
// would be a great deal of text nobody renders.
type MessageStat struct {
	At      time.Time
	Role    ai.Role
	Helpful *bool
}

// IsUser and IsModel mirror Message's own predicates.
//
// They exist so no caller has to know how a role is spelled. The stored value
// is "model", not "assistant", and a counter that guessed wrong would report
// zero coach replies without failing anything.
func (m MessageStat) IsUser() bool  { return m.Role == ai.RoleUser }
func (m MessageStat) IsModel() bool { return m.Role == ai.RoleModel }

// UserMessagesBetween returns the turns this person exchanged in a window,
// oldest first, capped at limit.
func (r *PostgresRepository) UserMessagesBetween(ctx context.Context, userID uuid.UUID, since, until time.Time, limit int) ([]MessageStat, error) {
	rows, err := r.q.UserMessagesBetween(ctx, conversationsdb.UserMessagesBetweenParams{
		UserID:      userID,
		FromTime:    since,
		ToTime:      until,
		ResultLimit: int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "user messages between")
	}

	out := make([]MessageStat, 0, len(rows))
	for _, row := range rows {
		out = append(out, MessageStat{At: row.CreatedAt, Role: ai.Role(row.Role), Helpful: row.Helpful})
	}
	return out, nil
}
