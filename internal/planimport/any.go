package planimport

import (
	"context"
	"log/slog"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/shared/middleware"
	"github.com/NorthAIProject/north-client/internal/users"
)

// PlanKind is what a file is a plan of.
type PlanKind string

const (
	KindWorkoutPlan PlanKind = "workout"
	KindMealPlan    PlanKind = "meal"
)

func (k PlanKind) other() PlanKind {
	if k == KindMealPlan {
		return KindWorkoutPlan
	}
	return KindMealPlan
}

// ParsedPlan is every plan one file held: a workout plan, a meal plan, or one
// of each. At least one is set.
type ParsedPlan struct {
	Workout *WorkoutDraft `json:"workout,omitempty"`
	Meal    *MealDraft    `json:"meal,omitempty"`
	// Unread says why the file's second plan could not be read, when the first
	// could.
	Unread string `json:"unread,omitempty"`
}

// ParseAny reads whatever plans a file holds, so nobody has to say which kind
// it is. It writes nothing.
//
// expect is the kind to try first, usually the screen the file was picked
// from: it saves a read when it is right and changes nothing when it is wrong.
func (s *Service) ParseAny(ctx context.Context, user users.User, filename string, data []byte, expect PlanKind) (ParsedPlan, error) {
	src, err := s.hold(ctx, user, filename, data, nil)
	if err != nil {
		return ParsedPlan{}, err
	}
	defer s.end(user.ID)

	first := expect
	if first != KindMealPlan {
		first = KindWorkoutPlan
	}
	if kind, ok := tableKind(src.Rows); ok {
		first = kind
	}

	var out ParsedPlan
	holdsOther, err := s.readInto(ctx, user, src, first, &out)
	if err != nil {
		refusal := err
		holdsOther = holdsOther || Holds(err) == first.other()
		switch {
		case ReasonOf(err) != ReasonNotAPlan:
			return ParsedPlan{}, err
		case !holdsOther && src.readByModel():
			return ParsedPlan{}, refuse(ReasonNotAPlan, i18n.T(ctx, "planimport.err.neither"))
		}
		if _, err = s.readInto(ctx, user, src, first.other(), &out); err != nil {
			if ReasonOf(err) != ReasonNotAPlan {
				return ParsedPlan{}, err
			}
			// A sheet's or a JSON file's refusal says what it should look like.
			if !src.readByModel() {
				return ParsedPlan{}, refusal
			}
			return ParsedPlan{}, refuse(ReasonNotAPlan, i18n.T(ctx, "planimport.err.neither"))
		}
		return out, nil
	}
	if !holdsOther {
		return out, nil
	}

	// The plan already read is worth having whatever happens to the second.
	if _, err := s.readInto(ctx, user, src, first.other(), &out); err != nil {
		middleware.FromContext(ctx).Warn("could not read a file's second plan",
			slog.String("plan", string(first.other())), slog.String("reason", string(ReasonOf(err))))
		out.Unread = i18n.T(ctx, "planimport.unread."+string(first.other()))
	}
	return out, nil
}

// readInto reads one kind of plan into out, and reports whether the source
// also holds the other kind.
func (s *Service) readInto(ctx context.Context, user users.User, src Source, kind PlanKind, out *ParsedPlan) (bool, error) {
	if kind == KindMealPlan {
		draft, holdsWorkout, err := s.readMeal(ctx, user, src, "")
		if err == nil {
			out.Meal = &draft
		}
		return holdsWorkout, err
	}
	draft, holdsMeal, err := s.readWorkout(ctx, user, src, "")
	if err == nil {
		out.Workout = &draft
	}
	return holdsMeal, err
}

// tableKind tells which kind of plan a sheet's columns describe. Both kinds
// accept a "Name" column, so the header matching more columns wins; a tie, or
// no header at all, settles nothing.
func tableKind(rows [][]string) (PlanKind, bool) {
	workout, meal := 0, 0
	for _, row := range rows[:min(len(rows), headerRows)] {
		workout = max(workout, len(mapHeader(row, workoutColumns)))
		meal = max(meal, len(mapHeader(row, mealColumns)))
	}
	switch {
	case workout > meal:
		return KindWorkoutPlan, true
	case meal > workout:
		return KindMealPlan, true
	}
	return "", false
}

// refusedSheet marks a sheet refused as a plan of kind whose columns are the
// other kind's.
func refusedSheet(err error, kind PlanKind, rows [][]string) error {
	var fe *FileError
	if apperr.As(err, &fe) && fe.Reason == ReasonNotAPlan {
		if is, ok := tableKind(rows); ok && is != kind {
			fe.Holds = is
		}
	}
	return err
}

// sayWhereItGoes rewrites the refusal of a file that is the other kind of plan
// to say so. Shipped apps still send a file to the importer for one kind.
func sayWhereItGoes(ctx context.Context, err error) error {
	holds := Holds(err)
	if holds == "" {
		return err
	}
	return &FileError{Reason: ReasonNotAPlan, Holds: holds, Message: i18n.T(ctx, "planimport.err.is_"+string(holds))}
}
