package plan

import (
	"context"
	"encoding/json"
	"strings"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
)

// MoveToolName is the coach's tool for moving one of this week's sessions.
const MoveToolName = "move_training_session"

// MoveCall is what that tool is called with: the session, the day it is on and
// the day it should be on.
type MoveCall struct {
	Session string `json:"session"`
	From    string `json:"from"`
	To      string `json:"to"`
}

// ParseMoveCall reads the tool's arguments, for the approval card and then for
// the move itself. Days come back as English weekday names.
func ParseMoveCall(raw json.RawMessage) (MoveCall, error) {
	var in MoveCall
	if err := json.Unmarshal(raw, &in); err != nil {
		return MoveCall{}, apperr.Wrap(apperr.ErrValidation, "those arguments were not the shape "+MoveToolName+" expects")
	}
	var fromOK, toOK bool
	in.Session = strings.TrimSpace(in.Session)
	in.From, fromOK = CanonicalWeekday(in.From)
	in.To, toOK = CanonicalWeekday(in.To)
	if in.Session == "" || !fromOK || !toOK {
		return MoveCall{}, apperr.Wrap(apperr.ErrValidation, "name the session, the day it is on (from) and the day to move it to (to)")
	}
	return in, nil
}

// Describe is the move in a sentence, in ctx's language.
func (m MoveCall) Describe(ctx context.Context) string {
	return i18n.Tf(ctx, "chat.approval.move", m.Session, longWeekday(ctx, m.From), longWeekday(ctx, m.To))
}

func longWeekday(ctx context.Context, name string) string {
	day, _ := parseWeekday(name)
	return i18n.T(ctx, "weekday.long."+string(rune('0'+int(day))))
}
