package trainingstats

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	trainingstatsdb "github.com/NorthAIProject/north-client/internal/trainingstats/db"
	"github.com/NorthAIProject/north-client/internal/trainingstats/tstat"
)

// Repository reads the one thing the lifts slice's year of sets cannot
// answer: a lift's rep records, which reach back over everything logged. It
// writes nothing; the package owns no tables.
type Repository struct {
	q *trainingstatsdb.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: trainingstatsdb.New(pool)}
}

// LiftIdentity is what the lift with this key is called now: its slug ("" for
// one typed in) and the name on its newest set. ErrNotFound when the person
// has never logged it.
func (r *Repository) LiftIdentity(ctx context.Context, userID uuid.UUID, key string) (slug, name string, err error) {
	row, err := r.q.LiftIdentity(ctx, trainingstatsdb.LiftIdentityParams{UserID: userID, Key: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", apperr.ErrNotFound
	}
	if err != nil {
		return "", "", apperr.Wrap(err, "lift %q", key)
	}
	return row.ExerciseSlug, row.ExerciseName, nil
}

// RepRecords is the heaviest working set at each rep count from 1 to
// tstat.MaxRecordReps for one lift, fewest reps first. See tstat.RepRecords
// for the rule; the query applies the same one.
func (r *Repository) RepRecords(ctx context.Context, userID uuid.UUID, key string) ([]tstat.RepRecord, error) {
	rows, err := r.q.RepRecords(ctx, trainingstatsdb.RepRecordsParams{UserID: userID, Key: key})
	if err != nil {
		return nil, apperr.Wrap(err, "rep records for %q", key)
	}
	out := make([]tstat.RepRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, tstat.RepRecord{Reps: int(row.Reps), WeightKg: row.WeightKg, On: row.LogDate.Time})
	}
	return out, nil
}
