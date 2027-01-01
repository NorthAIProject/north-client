package conversations

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// The list of threads: what each is called, what it last said, and finding one.

// Listed is a thread as a row in the list.
type Listed struct {
	Conversation
	// Preview is the last thing anybody said, on one line.
	Preview string
}

// Cursor is where a page of the list ended.
type Cursor struct {
	At time.Time
	ID uuid.UUID
}

// String is the cursor as a client hands it back. Opaque to clients.
func (c Cursor) String() string {
	return strconv.FormatInt(c.At.UnixMicro(), 10) + "." + c.ID.String()
}

// ParseCursor reads what String wrote.
func ParseCursor(s string) (Cursor, error) {
	at, id, _ := strings.Cut(s, ".")
	micros, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return Cursor{}, apperr.Wrap(apperr.ErrValidation, "not a cursor")
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return Cursor{}, apperr.Wrap(apperr.ErrValidation, "not a cursor")
	}
	return Cursor{At: time.UnixMicro(micros), ID: parsed}, nil
}

// maxQuery bounds a search. Nobody types more, and it is matched against every
// message of theirs.
const maxQuery = 100

// Search lists the threads that hold at least one message, newest first. A
// query keeps those whose title or visible messages contain it. next is nil on
// the last page.
func (s *Service) Search(ctx context.Context, userID uuid.UUID, query string, before *Cursor, limit int) (rows []Listed, next *Cursor, err error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err = s.repo.Search(ctx, userID, cut(strings.TrimSpace(query), maxQuery), before, limit+1)
	if err != nil || len(rows) <= limit {
		return rows, nil, err
	}
	rows = rows[:limit]
	last := rows[limit-1]
	return rows, &Cursor{At: last.UpdatedAt, ID: last.ID}, nil
}

var (
	markdownLink = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	markdownMark = regexp.MustCompile("(?m)^\\s*(#{1,6}|[-*+>]|\\d+\\.)\\s+|\\*\\*|__|`")
)

const maxPreview = 140

// Preview is a message as one plain line: no Markdown, no line breaks.
func Preview(text string) string {
	text = markdownMark.ReplaceAllString(markdownLink.ReplaceAllString(text, "$1"), "")
	return cut(strings.Join(strings.Fields(text), " "), maxPreview)
}

// cut shortens s to at most limit characters, not bytes, marking that it did.
func cut(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return strings.TrimSpace(string(r[:limit-1])) + "…"
}

// DisplayTitle is what the list shows. A thread without a name is told from
// the next by the day it was started, in the reader's language and time zone.
func (c Conversation) DisplayTitle(ctx context.Context, loc *time.Location) string {
	if t := strings.TrimSpace(c.Title); t != "" {
		return t
	}
	key := "chat.unnamed"
	if c.IsReflection() {
		key = "chat.unnamed.reflection"
	}
	return i18n.Tf(ctx, key, i18n.Date(ctx, c.CreatedAt.In(loc), "2 Jan"))
}

// NeedsTitle reports whether a thread is still unnamed.
func (c Conversation) NeedsTitle() bool { return strings.TrimSpace(c.Title) == "" }

// maxTitle is how long a name may be, in characters.
const maxTitle = 80

// Rename gives a thread the name somebody typed.
func (s *Service) Rename(ctx context.Context, id, userID uuid.UUID, title string) (Conversation, error) {
	title = strings.Join(strings.Fields(title), " ")
	var errs apperr.FieldErrors
	switch {
	case title == "":
		errs = errs.Add("title", "Give it a name.")
	case len([]rune(title)) > maxTitle:
		errs = errs.Add("title", "That name is too long.")
	}
	if err := errs.OrNil(); err != nil {
		return Conversation{}, err
	}
	return s.repo.Rename(ctx, id, userID, title)
}

// Name gives an unnamed thread the title a model wrote for it. A reply that is
// not a title is dropped, and the thread stays unnamed until a later turn says
// what it is about.
func (s *Service) Name(ctx context.Context, id, userID uuid.UUID, reply string) error {
	title, ok := titleFrom(reply)
	if !ok {
		return nil
	}
	return s.repo.Name(ctx, id, userID, title)
}

// Nameable reports whether a message says enough to name a thread after: at
// least two words. Asked to title "5" or "ß", a model describes the message
// instead.
func Nameable(message string) bool {
	return len(words(message)) >= 2
}

const maxTitleWords = 6

// aboutTheMessage are words a model uses when it describes the message it was
// shown rather than what the message is about.
var aboutTheMessage = []string{
	"message", "input", "greeting", "unclear", "untitled", "unspecified", "gibberish",
	"mensaje", "saludo", "entrada",
	"mensagem", "saudação", "saudacao", "cumprimento",
}

// titleFrom reads a model's reply as a title. A short one-line phrase is; a
// sentence, an explanation or a description of the message is not.
func titleFrom(reply string) (string, bool) {
	title := strings.Trim(strings.TrimSpace(reply), "\"'“”«»*#` ")
	title = strings.TrimRight(title, ".")
	spoken := words(title)
	if len(spoken) == 0 || strings.ContainsAny(title, "\r\n") ||
		len(strings.Fields(title)) > maxTitleWords || len([]rune(title)) > maxTitle {
		return "", false
	}
	for _, w := range spoken {
		if slices.Contains(aboutTheMessage, strings.ToLower(w)) {
			return "", false
		}
	}
	return title, true
}

// words are the runs of two or more letters in s.
func words(s string) []string {
	runs := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) })
	return slices.DeleteFunc(runs, func(w string) bool { return len([]rune(w)) < 2 })
}
