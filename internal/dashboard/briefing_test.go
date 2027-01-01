package dashboard_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/reports"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
)

type storedBriefings struct{ repo *reports.PostgresRepository }

func (b storedBriefings) LatestBriefing(ctx context.Context, userID uuid.UUID) (reports.Report, error) {
	return b.repo.LatestReady(ctx, userID, reports.KindDaily)
}

// The briefing's day is stored as a date. Read back as an instant it fell on
// the evening before for everyone west of UTC, who never saw a briefing.
func TestTodaysBriefingShowsInEveryZone(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	repo := reports.NewRepository(pool)
	svc := newDashboard(t, pool).WithBriefings(storedBriefings{repo})
	for _, zone := range []string{"America/Los_Angeles", "Pacific/Pago_Pago", "UTC", "Europe/Lisbon", "Pacific/Kiritimati"} {
		user := seedUser(t, pool, uuid.NewString()+"@north.test")
		user.Timezone = zone
		now := time.Now()
		write := func(at time.Time) reports.Report {
			t.Helper()
			rep, err := repo.Create(ctx, user.ID, reports.DayContaining(at, user.Location()), reports.KindDaily)
			if err != nil {
				t.Fatal(err)
			}
			if rep, err = repo.SaveGenerated(ctx, rep.ID, user.ID, "Good morning."); err != nil {
				t.Fatal(err)
			}
			return rep
		}

		write(now.AddDate(0, 0, -1))
		if snap, err := svc.Load(ctx, user, defaultRange(user)); err != nil || snap.Briefing != nil {
			t.Errorf("%s: yesterday's briefing shows as today's (%v)", zone, err)
		}
		today := write(now)
		if snap, err := svc.Load(ctx, user, defaultRange(user)); err != nil || snap.Briefing == nil || snap.Briefing.ID != today.ID {
			t.Errorf("%s: today's briefing is missing (%v)", zone, err)
		}
	}
}
