package health

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/analytics"
	"github.com/NorthAIProject/north-client/internal/awards/award"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/stats/stat"
)

type Service struct {
	repo Repository

	// Set by WithWorkouts. Nil is the ordinary state for a deployment that
	// only accepts readings.
	activities ActivityImporter
	biometrics BiometricsLookup

	// funnel is nil-safe: no PostHog key, no events.
	funnel *analytics.Funnel

	awards Awards
}

// Awards checks a person's badges after a write. awards.Service satisfies it.
type Awards interface {
	Check(ctx context.Context, userID uuid.UUID, at time.Time, areas ...award.Area)
}

func (s *Service) WithAwards(a Awards) *Service {
	s.awards = a
	return s
}

// Repository is the persistence Service needs. Service names it rather than
// the Postgres type so the database stays a detail of the composition root:
// NewRepository is what the process wires, and a test can hand Service
// anything that keeps health readings.
type Repository interface {
	HasFromSource(ctx context.Context, userID uuid.UUID, source string) (bool, error)
	Save(ctx context.Context, userID uuid.UUID, source string, readings []Reading) (int, error)
	Between(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) ([]Stored, error)
	Latest(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) (Stored, bool, error)
	Stats(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) (metricStats, error)
	DeleteBySource(ctx context.Context, userID uuid.UUID, source string) error
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// WithFunnel attaches product analytics: the phone's first delivery counts
// as Apple Health connected.
func (s *Service) WithFunnel(f *analytics.Funnel) *Service {
	s.funnel = f
	return s
}

// Ingest records a payload of readings for one provider.
//
// Source is a parameter rather than a field on Reading because it describes the
// whole delivery, not each measurement: one POST is one provider's readings.
// The HTTP surface takes it from the URL path, so a single token can push from
// a phone bridge and a laptop script without the two landing in the same
// bucket — and so a person can later disconnect one without losing the other.
func (s *Service) Ingest(ctx context.Context, userID uuid.UUID, source string, readings []Reading) (Result, error) {
	if err := validate(source, readings); err != nil {
		return Result{}, err
	}

	// A phone health store has no connect step: the app simply starts
	// sending. The first delivery is therefore the moment it counts as a
	// source, and the check runs only when there is a funnel to tell.
	first := false
	if isDeviceSource(source) && s.funnel != nil {
		had, err := s.repo.HasFromSource(ctx, userID, source)
		if err != nil {
			return Result{}, err
		}
		first = !had
	}

	written, err := s.repo.Save(ctx, userID, source, readings)
	if err != nil {
		return Result{}, err
	}
	// Only a connected device counts toward connected_30; a typed cuff reading
	// does not, so it skips the check.
	if s.awards != nil && written > 0 && isDeviceSource(source) {
		s.awards.Check(ctx, userID, time.Now(), award.Body)
	}
	if first && written > 0 {
		s.funnel.SourceConnected(ctx, userID, source)
	}
	return Result{Written: written}, nil
}

// Between returns one metric's readings inside a half-open window, newest
// first.
func (s *Service) Between(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) ([]Stored, error) {
	return s.repo.Between(ctx, userID, metric, since, until)
}

// Latest returns the newest of one metric's readings inside a half-open
// window; false when the window holds none.
func (s *Service) Latest(ctx context.Context, userID uuid.UUID, metric string, since, until time.Time) (Stored, bool, error) {
	return s.repo.Latest(ctx, userID, metric, since, until)
}

// Summary renders the headline metrics of the last `days` days as sentences,
// newest window first.
//
// Metrics with no readings in the window produce no line at all. Saying
// "Resting heart rate — no data" for every metric a person does not track
// would fill the coach's context with absences, and an absence is not a
// signal: most people wear one device measuring three things.
func (s *Service) Summary(ctx context.Context, userID uuid.UUID, now time.Time, days int) ([]string, error) {
	if days <= 0 {
		days = defaultSummaryDays
	}
	since := now.AddDate(0, 0, -days)

	// The usual is the same weeks the insights pages place a day against,
	// taken before the window so the window is never compared with itself.
	usualSince := since.AddDate(0, 0, -stat.BaselineWindow)

	lines := make([]string, 0, len(headlines))
	hrv, _, err := HRV(ctx, s.repo, userID, since, now)
	if err != nil {
		return nil, err
	}
	for _, h := range headlines {
		if h.metric == MetricHRVSDNN {
			h.metric = hrv
		}
		stats, err := s.repo.Stats(ctx, userID, h.metric, since, now)
		if err != nil {
			return nil, err
		}
		if stats.readings == 0 {
			continue
		}
		usual, err := s.repo.Stats(ctx, userID, h.metric, usualSince, since)
		if err != nil {
			return nil, err
		}
		if line, ok := h.describe(stats, days, usual); ok {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// defaultSummaryDays is the window the coach reads.
//
// A week: long enough that one bad night does not read as a trend, short
// enough that it still describes now rather than last month.
const defaultSummaryDays = 7

// Forget removes everything one provider ever wrote for this person.
//
// Memory is a product feature and North does not discard history on its own —
// but a person disconnecting a provider is the explicit request that the
// memory rules make room for.
func (s *Service) Forget(ctx context.Context, userID uuid.UUID, source string) error {
	return s.repo.DeleteBySource(ctx, userID, source)
}

// RecordBloodPressure stores one hand-typed cuff reading as two metrics under
// the manual source. At defaults to now.
//
// The bounds are wide typo guards, not a clinical opinion: they catch the
// numbers entered the wrong way round and a missing digit.
func (s *Service) RecordBloodPressure(ctx context.Context, userID uuid.UUID, systolic, diastolic int, at *time.Time) (Result, error) {
	var errs apperr.FieldErrors
	if systolic < 60 || systolic > 260 {
		errs = errs.Add("systolic", "Systolic is usually between 60 and 260.")
	}
	if diastolic < 30 || diastolic > 160 {
		errs = errs.Add("diastolic", "Diastolic is usually between 30 and 160.")
	}
	if len(errs) == 0 && diastolic >= systolic {
		errs = errs.Add("diastolic", "Diastolic is the lower number.")
	}
	if len(errs) > 0 {
		return Result{}, errs
	}
	when := time.Now()
	if at != nil {
		when = *at
	}
	return s.Ingest(ctx, userID, SourceManual, []Reading{
		{Metric: MetricSystolic, Value: float64(systolic), Unit: "mmHg", StartedAt: when},
		{Metric: MetricDiastolic, Value: float64(diastolic), Unit: "mmHg", StartedAt: when},
	})
}
