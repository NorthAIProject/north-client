// Package conversations owns the record of what was said.
//
// It stores and retrieves; it does not decide what the coach replies. That is
// internal/coach. Keeping the two apart is what lets Telegram and MCP reuse the
// same history without inheriting the web request cycle.
package conversations

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
)

const (
	KindChat       = "chat"
	KindReflection = "reflection"
)

// Conversation is one continuous thread with the coach.
type Conversation struct {
	ID     uuid.UUID
	UserID uuid.UUID

	// Title is generated from the opening message. Empty until then.
	Title string

	// Kind is chat (default) or reflection. Reflection is the same coach
	// with a different prompt and a required closing summary.
	Kind string

	// Summary is the closing write-up of a reflection. Empty on chat
	// threads and on an in-progress reflection.
	Summary string

	// ContextSummary is the rolling compaction of turns that no longer fit in
	// the context window. Distinct from Summary: that one is a reflection's
	// closing write-up and is what Ended() reads. This one exists on any long
	// thread, says nothing about whether it is finished, and is never shown to
	// the person — the UI still lists every message.
	ContextSummary string

	// ContextSummaryThrough is the newest turn ContextSummary covers. Nil when
	// nothing has been summarised yet.
	ContextSummaryThrough *time.Time

	CreatedAt time.Time
	UpdatedAt time.Time
}

// HasContextSummary reports whether there is compacted history to put in front
// of the model.
func (c Conversation) HasContextSummary() bool {
	return strings.TrimSpace(c.ContextSummary) != ""
}

// IsReflection reports whether this thread is a structured reflection.
func (c Conversation) IsReflection() bool { return c.Kind == KindReflection }

// Ended reports whether a reflection has written its summary.
func (c Conversation) Ended() bool {
	return c.IsReflection() && strings.TrimSpace(c.Summary) != ""
}

// Pending is a thread the memory extractor has work to do on.
//
// Deliberately not a Conversation: the sweep needs an id and an owner and
// nothing else, and loading whole rows to throw away every field but two would
// make a background pass over the table more expensive than the work it
// schedules.
type Pending struct {
	ID     uuid.UUID
	UserID uuid.UUID
}

// DisplayTitle is what the sidebar shows, including for a thread whose title
// has not been generated yet.
func (c Conversation) DisplayTitle() string {
	if t := strings.TrimSpace(c.Title); t != "" {
		return t
	}
	if c.IsReflection() {
		return "Reflection"
	}
	return "New conversation"
}

// Message is one turn.
type Message struct {
	ID             uuid.UUID
	ConversationID uuid.UUID
	Role           ai.Role
	Content        string

	// Attachments referenced by this message. Text lives in Content so it stays
	// directly searchable.
	Parts []Attachment

	Usage    *ai.Usage
	Model    string
	Provider string

	// EvidenceRefs are the stored facts the coach drew on for this reply, in
	// "memory:<uuid>" / "chunk:<id>" form. Model and Provider record which LLM
	// wrote the words; this records what it was working from.
	EvidenceRefs []string

	// ToolCalls are the tools the model asked for on this turn, and ToolResults
	// are what they answered. Only one of the two is ever set: a call is the
	// model's turn, a result is carried back on the user's.
	//
	// Stored rather than kept in memory because a turn can pause — a write
	// waits for the person to approve it — and the request has to be rebuilt
	// from the database when they do.
	ToolCalls   []ai.ToolCall
	ToolResults []ai.ToolResult

	// ProviderState travels with ToolCalls so a resumed turn replays what the
	// provider needs; see ai.Message.ProviderState.
	ProviderState json.RawMessage

	// Helpful is whether the person said this reply helped. Nil means they did
	// not say, which is the common case and deliberately distinct from "no".
	Helpful *bool

	// Origin says whether this turn answered the person or arrived on its own,
	// and SourceLabel names what sent it ("Daily briefing", "Standing task").
	// A reply leaves the label empty.
	Origin      Origin
	SourceLabel string

	CreatedAt time.Time
}

// Origin is why a message exists: somebody asked, or something scheduled
// spoke first.
type Origin string

const (
	OriginReply     Origin = "reply"
	OriginProactive Origin = "proactive"
)

// Source labels this build writes. Stored as words rather than codes (see the
// message_origin migration); the chat maps these onto translated captions and
// shows anything else as "From {label}".
const (
	SourceDailyBriefing = "Daily briefing"
	SourceStandingTask  = "Standing task"
	// SourceCoachCheckIn is the coach's one unprompted message of the day:
	// it noticed something (internal/outreach) and spoke first.
	SourceCoachCheckIn = "Coach check-in"
)

// Provenance is where a model turn came from. The zero value is an ordinary
// reply, so every caller that is answering somebody passes Provenance{}.
type Provenance struct {
	Origin      Origin
	SourceLabel string
}

// Proactive is the provenance of a turn nobody asked for.
func Proactive(sourceLabel string) Provenance {
	return Provenance{Origin: OriginProactive, SourceLabel: sourceLabel}
}

// IsProactive reports whether this turn arrived without being asked for.
func (m Message) IsProactive() bool { return m.Origin == OriginProactive }

// Rated reports whether the person answered either way about this reply.
func (m Message) Rated() bool { return m.Helpful != nil }

// RatedHelpful and RatedUnhelpful are the two answered states, kept as separate
// questions so a template never has to dereference the pointer itself.
func (m Message) RatedHelpful() bool   { return m.Helpful != nil && *m.Helpful }
func (m Message) RatedUnhelpful() bool { return m.Helpful != nil && !*m.Helpful }

// Attachment is a file referenced by a message.
type Attachment struct {
	// MediaID points at North's own record in internal/media, which is the
	// durable copy. Provider file URIs expire within days.
	MediaID  uuid.UUID `json:"media_id"`
	Kind     string    `json:"kind"`
	MIMEType string    `json:"mime_type"`
	Name     string    `json:"name"`
}

// Evidence ref kinds, as stored in EvidenceRefs.
//
// Declared by the package that owns the column rather than by the one that
// writes it: internal/coach builds these refs, but it also renders web/chat,
// and a template that needed to read a ref would have to import the service
// that produced it. The vocabulary of a stored column belongs with the column.
const (
	EvidenceKindMemory = "memory"
	EvidenceKindChunk  = "chunk"

	// EvidenceKindExercise records a catalogue exercise the coach looked up
	// while writing the reply. Unlike the other two it is not something the
	// model cited: it is something it fetched, which is a stronger claim and
	// the reason the chat can draw the muscles worked without asking the model
	// to name them again in a format a template could parse.
	EvidenceKindExercise = "exercise"
)

// IsToolTurn reports whether this turn exists for the model rather than the
// reader: a tool call or the result handed back to it. Both carry no text.
func (m Message) IsToolTurn() bool { return len(m.ToolCalls) > 0 || len(m.ToolResults) > 0 }

func (m Message) IsUser() bool  { return m.Role == ai.RoleUser }
func (m Message) IsModel() bool { return m.Role == ai.RoleModel }

// ChunkIDs is the document passages this reply drew on.
//
// Memory refs are dropped: a stored fact has no line range and no page to open,
// so there is nothing a reader could check. A ref that does not parse is
// dropped too — this is a text column, and a malformed value in it should cost
// a reply one source rather than fail the page.
func (m Message) ChunkIDs() []string {
	out := make([]string, 0, len(m.EvidenceRefs))
	for _, ref := range m.EvidenceRefs {
		kind, id, found := strings.Cut(ref, ":")
		if found && id != "" && kind == EvidenceKindChunk {
			out = append(out, id)
		}
	}
	return out
}

// ExerciseSlugs is the catalogue exercises the coach read while writing this
// reply, in the order it read them.
//
// Slugs rather than ids because that is what get_exercise takes and what the
// catalogue is addressed by everywhere else.
func (m Message) ExerciseSlugs() []string {
	out := make([]string, 0, len(m.EvidenceRefs))
	for _, ref := range m.EvidenceRefs {
		kind, slug, found := strings.Cut(ref, ":")
		if found && slug != "" && kind == EvidenceKindExercise {
			out = append(out, slug)
		}
	}
	return out
}

// ToAIMessages converts stored history into the form the AI layer expects.
//
// Attachments become a short text note here, not the file bytes. Inlining every
// past photo would blow the context window; the current turn is hydrated by
// the coach after this, once, from storage.
func ToAIMessages(messages []Message) []ai.Message {
	messages = pairToolTurns(trimWindowEdge(messages))

	out := make([]ai.Message, 0, len(messages))
	for _, m := range messages {
		// A tool turn carries no text, so the emptiness rule below would drop
		// exactly the turns a resumed request needs. Passed through first.
		switch {
		case len(m.ToolCalls) > 0:
			call := ai.ToolCallMessage(m.ToolCalls)
			call.ProviderState = m.ProviderState
			out = append(out, call)
			continue
		case len(m.ToolResults) > 0:
			out = append(out, ai.ToolResultMessage(m.ToolResults))
			continue
		}

		parts := messageParts(m)
		if len(parts) == 0 {
			// An empty turn carries nothing and some providers reject it.
			continue
		}

		if m.IsProactive() && m.IsModel() {
			out = appendProactive(out, m, parts)
			continue
		}

		out = append(out, ai.Message{
			Role:  m.Role,
			Parts: parts,
		})
	}
	return out
}

// trimWindowEdge drops the tool rows a window of history starts with.
//
// Recent is a plain LIMIT, so the cut can land anywhere in a tool turn. A result
// whose call fell outside it is refused with a 400 by every provider, and the
// thread stays broken until the window slides past the cut. A call and result
// that both survived go too: with the question that prompted them gone they say
// little, and Gemini refuses a function call that does not follow a user turn.
//
// A window with no words in it at all, a long chain of approvals, is what a
// resumed turn is made of, so there only leading results are dropped.
func trimWindowEdge(messages []Message) []Message {
	firstCall := -1
	for i, m := range messages {
		switch {
		case len(m.ToolResults) > 0:
		case len(m.ToolCalls) > 0:
			if firstCall < 0 {
				firstCall = i
			}
		case len(messageParts(m)) > 0:
			return messages[i:]
		}
	}
	if firstCall < 0 {
		return nil
	}
	return messages[firstCall:]
}

// unansweredCall is the result given to a call that has none. The usual cause
// is an approval card the person typed past; a result that failed to save looks
// the same, so it does not claim the tool never ran.
const unansweredCall = "No result was recorded for this. The person may not have answered the request to approve it. " +
	"Do not say it was done, and do not try again unless they ask."

// pairToolTurns puts every tool call directly before its result.
//
// Stored history does not promise that. A write waits for approval, and the
// person can type instead of answering the card, or answer it several turns
// later. Every provider refuses a call followed by anything but its result, so
// one such row used to fail every later request on the thread.
//
//   - A call nobody answered gets a result that says so.
//   - A call answered after the person said more moves down to its result, not
//     the other way round: a result that is last is owed a reply, and a request
//     that ends on the model's own turn is refused.
//   - A result whose call is not in the window is dropped.
//
// Only the coach's own words between a call and its result are left alone:
// they belong to the same turn.
func pairToolTurns(messages []Message) []Message {
	out := make([]Message, 0, len(messages))
	moved := map[int]Message{}
	paired := map[int]bool{}

	for i, m := range messages {
		switch {
		case len(m.ToolCalls) > 0:
			at, interrupted := resultOf(messages, i)
			switch {
			case at < 0:
				out = append(out, m, unanswered(m))
			case interrupted:
				// The recorded thinking has to open the turn it was written in,
				// and this call no longer does.
				m.ProviderState = nil
				moved[at] = m
			default:
				paired[at] = true
				out = append(out, m)
			}
		case len(m.ToolResults) > 0:
			if call, ok := moved[i]; ok {
				out = append(out, call, m)
			} else if paired[i] {
				out = append(out, m)
			}
		default:
			out = append(out, m)
		}
	}
	return out
}

// resultOf finds the row answering the call at i, or -1. interrupted reports
// that the person said something, or another tool ran, in between.
func resultOf(messages []Message, i int) (at int, interrupted bool) {
	ids := make(map[string]bool, len(messages[i].ToolCalls))
	for _, call := range messages[i].ToolCalls {
		ids[call.ID] = true
	}
	for j := i + 1; j < len(messages); j++ {
		m := messages[j]
		for _, result := range m.ToolResults {
			if ids[result.ID] {
				return j, interrupted
			}
		}
		for _, call := range m.ToolCalls {
			// Gemini's ids are made up per turn and repeat across them.
			if ids[call.ID] {
				return -1, false
			}
		}
		if m.IsUser() || m.IsToolTurn() {
			interrupted = true
		}
	}
	return -1, false
}

func unanswered(call Message) Message {
	results := make([]ai.ToolResult, 0, len(call.ToolCalls))
	for _, c := range call.ToolCalls {
		results = append(results, ai.ToolResult{ID: c.ID, Name: c.Name, Content: unansweredCall})
	}
	return Message{Role: ai.RoleUser, ToolResults: results}
}

// proactiveOpening stands in for the question nobody asked when a thread
// begins with a message Khepri sent on its own.
const proactiveOpening = "[No message from the person yet: Rumosol started this thread.]"

// appendProactive adds a turn nobody asked for without breaking the
// alternation every provider expects.
//
// A proactive message follows whatever came before it, which is usually the
// coach's own last reply: two model turns in a row, which some providers
// reject. So it is folded into the model turn before it when there is one,
// and a thread that opens with one gets a short user turn in front. Either
// way it is marked, so the model reads it as something it sent unprompted
// rather than as an answer to the last question.
func appendProactive(out []ai.Message, m Message, parts []ai.Part) []ai.Message {
	label := strings.TrimSpace(m.SourceLabel)
	if label == "" {
		label = "Proactive message"
	}
	marked := append([]ai.Part{ai.TextPart("[Sent unprompted — " + label + "]")}, parts...)

	if n := len(out); n > 0 {
		last := out[n-1]
		// Not into a tool call, which some providers send without its text.
		if last.Role == ai.RoleModel && len(last.ToolCalls) == 0 {
			out[n-1].Parts = append(append([]ai.Part{}, last.Parts...), marked...)
			return out
		}
		return append(out, ai.Message{Role: ai.RoleModel, Parts: marked})
	}

	return append(out,
		ai.UserText(proactiveOpening),
		ai.Message{Role: ai.RoleModel, Parts: marked},
	)
}

func messageParts(m Message) []ai.Part {
	parts := make([]ai.Part, 0, 1+len(m.Parts))
	if text := strings.TrimSpace(m.Content); text != "" {
		parts = append(parts, ai.TextPart(text))
	}
	for _, a := range m.Parts {
		parts = append(parts, ai.TextPart(AttachmentNote(a)))
	}
	return parts
}

// AttachmentNote is the stand-in a past file becomes in history: enough for
// the model to know a photo arrived, not the photo itself.
func AttachmentNote(a Attachment) string {
	label := "file"
	switch a.Kind {
	case "image":
		label = "photo"
	case "video":
		label = "video"
	}
	if name := strings.TrimSpace(a.Name); name != "" {
		return "[" + label + ": " + name + "]"
	}
	return "[" + label + "]"
}
