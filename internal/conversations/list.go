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
	when := time.UnixMicro(micros).UTC()
	if y := when.Year(); y < 1 || y > 9999 {
		// Past what a timestamp column can be compared with.
		return Cursor{}, apperr.Wrap(apperr.ErrValidation, "not a cursor")
	}
	return Cursor{At: when, ID: parsed}, nil
}

// maxQuery bounds a search. Nobody types more, and it is matched against every
// message of theirs.
const (
	maxQuery = 100
	maxPage  = 100
)

// Search lists the threads that hold at least one message, newest first. A
// query keeps those whose title or visible messages contain it. next is nil on
// the last page.
func (s *Service) Search(ctx context.Context, userID uuid.UUID, query string, before *Cursor, limit int) (rows []Listed, next *Cursor, err error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, maxPage)
	query = strings.TrimSpace(printable(query))
	if r := []rune(query); len(r) > maxQuery {
		query = string(r[:maxQuery])
	}
	rows, err = s.repo.Search(ctx, userID, query, before, limit+1)
	if err != nil || len(rows) <= limit {
		return rows, nil, err
	}
	rows = rows[:limit]
	last := rows[limit-1]
	return rows, &Cursor{At: last.UpdatedAt, ID: last.ID}, nil
}

// printable drops what a text column refuses or a reader cannot see: broken
// UTF-8 and control characters.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// visible reports whether s shows anything at all. Zero-width characters
// alone do not.
func visible(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) })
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
	title = strings.Join(strings.Fields(printable(title)), " ")
	var errs apperr.FieldErrors
	switch {
	case !visible(title):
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
	return len(words(attachment.ReplaceAllString(message, ""))) >= 2
}

// attachment is what stands in a message for a file sent with it, such as
// "[photo: IMG_1234.jpg]": a name nobody typed.
var attachment = regexp.MustCompile(`\[[a-z]+(: [^\]]*)?\]`)

const maxTitleWords = 6

// A model that cannot name a subject describes the message it was shown, and
// one that ignores its instructions answers it. Neither is a title.
var (
	// describes matches such a description in any position, describesAtEnd only
	// as the last word: "Single character input" is one, "Protein input per
	// day" and "Entrada en calor" are subjects.
	describes      = []string{"greeting", "unclear", "untitled", "unspecified", "gibberish", "saludo", "saudação", "saudacao"}
	describesAtEnd = []string{"message", "input", "mensaje", "mensagem", "entrada"}
	// answers are how a sentence about the person, or to them, begins.
	answers = regexp.MustCompile(`(?i)^(i|i'm|i’m|sure|here's|here’s|here is|(the )?(user|person))\b`)
	label   = regexp.MustCompile(`(?i)^(title|título|titulo)\s*:\s*`)
)

// titleFrom reads a model's reply as a title. A short one-line phrase is; a
// sentence, an explanation or a description of the message is not.
func titleFrom(reply string) (string, bool) {
	const wrapping = "\"'“”«»*#`- "
	title := strings.Trim(strings.TrimSpace(printable(reply)), wrapping)
	title = strings.Trim(label.ReplaceAllString(title, ""), wrapping)
	title = strings.TrimRight(title, ".")
	spoken := words(title)
	if len(spoken) == 0 || strings.ContainsAny(title, "\r\n") || answers.MatchString(title) ||
		len(strings.Fields(title)) > maxTitleWords || len([]rune(title)) > maxTitle {
		return "", false
	}
	for _, w := range spoken {
		if slices.Contains(describes, strings.ToLower(w)) {
			return "", false
		}
	}
	if slices.Contains(describesAtEnd, strings.ToLower(spoken[len(spoken)-1])) {
		return "", false
	}
	return title, true
}

// words are the runs of two or more letters in s.
func words(s string) []string {
	runs := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) })
	return slices.DeleteFunc(runs, func(w string) bool { return len([]rune(w)) < 2 })
}
