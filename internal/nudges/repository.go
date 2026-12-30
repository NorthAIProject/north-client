package nudges

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	nudgesdb "github.com/NorthAIProject/north-client/internal/nudges/db"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
	q    *nudgesdb.Queries
}

var _ Repository = (*PostgresRepository)(nil)

func NewRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, q: nudgesdb.New(pool)}
}

// Draft is a nudge to insert if the dedupe key is new.
type Draft struct {
	Kind      string
	DedupeKey string
	Title     string
	Body      string
	Href      string

	// Everywhere sends the nudge to Telegram and Web Push even for a kind
	// that normally stays in the bell. Not stored: it is how this one is
	// delivered, not what it is.
	Everywhere bool

	// Push sends the nudge to Web Push, but not Telegram, even for a kind that
	// normally stays in the bell. For a message whose body already reached
	// Telegram by another route (the daily briefing) and so would arrive there
	// twice, but has not reached the lock screen. Not stored, like Everywhere.
	Push bool

	// Alarm is raised even in quiet hours: a medication reminder is a time
	// the person chose, not North deciding to speak. Not stored, like Push.
	Alarm bool
}

func (r *PostgresRepository) Insert(ctx context.Context, userID uuid.UUID, d Draft) (Nudge, bool, error) {
	row, err := r.q.InsertNudge(ctx, nudgesdb.InsertNudgeParams{
		UserID:    userID,
		Kind:      d.Kind,
		DedupeKey: d.DedupeKey,
		Title:     d.Title,
		Body:      d.Body,
		Href:      d.Href,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Nudge{}, false, nil
		}
		return Nudge{}, false, apperr.Wrap(err, "insert nudge")
	}
	return fromDB(row), true, nil
}

func (r *PostgresRepository) ListOpen(ctx context.Context, userID uuid.UUID, limit int) ([]Nudge, error) {
	rows, err := r.q.ListOpenNudges(ctx, nudgesdb.ListOpenNudgesParams{
		UserID: userID,
		Limit:  int32(limit),
	})
	if err != nil {
		return nil, apperr.Wrap(err, "list open nudges")
	}
	out := make([]Nudge, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromDB(row))
	}
	return out, nil
}

func (r *PostgresRepository) CountUnread(ctx context.Context, userID uuid.UUID) (int, error) {
	n, err := r.q.CountUnreadNudges(ctx, userID)
	if err != nil {
		return 0, apperr.Wrap(err, "count unread nudges")
	}
	return int(n), nil
}

func (r *PostgresRepository) MarkRead(ctx context.Context, id, userID uuid.UUID) (Nudge, error) {
	row, err := r.q.MarkNudgeRead(ctx, nudgesdb.MarkNudgeReadParams{ID: id, UserID: userID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Nudge{}, apperr.ErrNotFound
		}
		return Nudge{}, apperr.Wrap(err, "mark nudge read")
	}
	return fromDB(row), nil
}

func (r *PostgresRepository) Dismiss(ctx context.Context, id, userID uuid.UUID) (Nudge, error) {
	row, err := r.q.DismissNudge(ctx, nudgesdb.DismissNudgeParams{ID: id, UserID: userID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Nudge{}, apperr.ErrNotFound
		}
		return Nudge{}, apperr.Wrap(err, "dismiss nudge")
	}
	return fromDB(row), nil
}

// ResolveForDay closes every nudge of kind raised for the local day, and
// returns them all — including ones the person had already dismissed.
func (r *PostgresRepository) ResolveForDay(ctx context.Context, userID uuid.UUID, kind, day string) ([]Nudge, error) {
	rows, err := r.q.ResolveNudgesForDay(ctx, nudgesdb.ResolveNudgesForDayParams{UserID: userID, Kind: kind, Day: day})
	if err != nil {
		return nil, apperr.Wrap(err, "resolve nudges for day")
	}
	out := make([]Nudge, 0, len(rows))
	for _, row := range rows {
		out = append(out, fromDB(row))
	}
	return out, nil
}

// CountForDay is how many nudges of these kinds were raised for a local day.
func (r *PostgresRepository) CountForDay(ctx context.Context, userID uuid.UUID, kinds []string, day string) (int, error) {
	n, err := r.q.CountNudgesForDay(ctx, nudgesdb.CountNudgesForDayParams{UserID: userID, Kinds: kinds, Day: day})
	if err != nil {
		return 0, apperr.Wrap(err, "count nudges for day")
	}
	return int(n), nil
}

// Open marks a nudge read and returns it, dismissed or not.
func (r *PostgresRepository) Open(ctx context.Context, id, userID uuid.UUID) (Nudge, error) {
	row, err := r.q.OpenNudge(ctx, nudgesdb.OpenNudgeParams{ID: id, UserID: userID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Nudge{}, apperr.ErrNotFound
		}
		return Nudge{}, apperr.Wrap(err, "open nudge")
	}
	return fromDB(row), nil
}

// DismissBefore closes the open nudges of these kinds raised for a local day
// before the given one.
func (r *PostgresRepository) DismissBefore(ctx context.Context, userID uuid.UUID, kinds []string, day string) error {
	if err := r.q.DismissNudgesBefore(ctx, nudgesdb.DismissNudgesBeforeParams{UserID: userID, Kinds: kinds, Day: day}); err != nil {
		return apperr.Wrap(err, "dismiss earlier nudges")
	}
	return nil
}

func fromDB(row nudgesdb.UserNudge) Nudge {
	return Nudge{
		ID:          row.ID,
		UserID:      row.UserID,
		Kind:        row.Kind,
		DedupeKey:   row.DedupeKey,
		Title:       row.Title,
		Body:        row.Body,
		Href:        row.Href,
		ReadAt:      row.ReadAt,
		DismissedAt: row.DismissedAt,
		CreatedAt:   row.CreatedAt,
	}
}
