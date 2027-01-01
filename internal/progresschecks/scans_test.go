package progresschecks_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/media"
	"github.com/NorthAIProject/north-client/internal/progresschecks"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

func TestScansAreTheirOwnPoints(t *testing.T) {
	f := newFixture(t)
	older, err := f.svc.AddScan(f.ctx, f.user, progresschecks.Scan{ScannedOn: date(2026, 8, 1), Method: "dexa", BodyFatPct: 19.84})
	if err != nil || older.BodyFatPct != 19.8 {
		t.Fatalf("add: %+v, %v", older, err)
	}
	if _, err = f.svc.AddScan(f.ctx, f.user, progresschecks.Scan{Method: "other", BodyFatPct: 18}); err != nil {
		t.Fatalf("add today's: %v", err)
	}
	scans, err := f.svc.Scans(f.ctx, f.user)
	if err != nil || len(scans) != 2 || !scans[0].ScannedOn.Equal(date(2026, 10, 15)) {
		t.Fatalf("scans = %+v, %v; want newest first, dated the local day", scans, err)
	}

	if err = f.svc.DeleteScan(f.ctx, users.User{ID: uuid.New()}, older.ID); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("a stranger's delete: err = %v", err)
	}
	if err = f.svc.DeleteScan(f.ctx, f.user, older.ID); err != nil {
		t.Errorf("delete: %v", err)
	}

	_, err = f.svc.AddScan(f.ctx, f.user, progresschecks.Scan{ScannedOn: date(2026, 10, 16), Method: "guess", BodyFatPct: 90})
	var fe apperr.FieldErrors
	if !apperr.As(err, &fe) || len(fe.Messages()) != 3 {
		t.Errorf("a bad scan: err = %v, want the date, method and percentage refused", err)
	}
}

func TestScansShape(t *testing.T) {
	t.Parallel()
	apitest.AssertGolden(t, "body_scans.golden.json", progresschecks.ProjectScans([]progresschecks.Scan{{
		ID:        uuid.MustParse("44444444-4444-4444-4444-444444444444"),
		ScannedOn: date(2026, 9, 1), Method: "dexa", BodyFatPct: 19.8,
	}}))
}

// keptCheck saves a check with a reading and its photos kept.
func keptCheck(t *testing.T, f *fixture) progresschecks.Check {
	t.Helper()
	got, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide())
	if err != nil {
		t.Fatal(err)
	}
	check, err := f.svc.Save(f.ctx, f.user, progresschecks.Input{
		Measurements: progresscheck.Measurements{WeightKg: ptr(97), WaistCm: ptr(89), NeckCm: ptr(39.5)},
		Setup:        progresscheck.Setup{HeightCm: ptr(182), Profile: bodycomp.Male, Estimated: []string{}},
		Source:       progresscheck.SourceAssisted, AssistConfidence: "medium", AssistNotes: "Chest hidden by arms.",
		PhotoEstimateID: &got.Estimate.ID,
	}, frontAndSide())
	if err != nil {
		t.Fatal(err)
	}
	return check
}

func TestDeletePhotosKeepsTheNumbers(t *testing.T) {
	f, app := bodyFatFixture(t, usableReply)
	first, second := keptCheck(t, f), keptCheck(t, f)
	app.replies = []string{`{"summary":"Little visible change.","confidence":"medium","limits":""}`}
	if _, err := f.svc.Compare(f.ctx, f.user); err != nil {
		t.Fatalf("compare: %v", err)
	}
	app.replies = []string{usableReply}
	unsaved, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide())
	if err != nil {
		t.Fatal(err)
	}
	if len(f.store.objs) != 4 {
		t.Fatalf("%d photos stored, want 4", len(f.store.objs))
	}

	if err = f.svc.DeletePhotos(f.ctx, f.user); err != nil {
		t.Fatalf("delete photos: %v", err)
	}
	if len(f.store.objs) != 0 {
		t.Errorf("%d files left in storage", len(f.store.objs))
	}
	if _, _, ok, _ := f.svc.SavedComparison(f.ctx, f.user); ok {
		t.Error("the comparison outlived its photos")
	}
	if _, err = f.svc.Save(f.ctx, f.user, progresschecks.Input{PhotoEstimateID: &unsaved.Estimate.ID}, nil); !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("an unsaved reading survived: err = %v", err)
	}
	for _, before := range []progresschecks.Check{first, second} {
		got, getErr := f.svc.Get(f.ctx, f.user, before.ID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		if _, mediaErr := f.media.GetMedia(f.ctx, before.Photos[0].MediaID, f.user.ID); !apperr.Is(mediaErr, apperr.ErrNotFound) {
			t.Errorf("media record still there: %v", mediaErr)
		}
		if len(got.Photos) != 0 || got.AssistNotes != "" || len(got.PhotoEstimate.VisualCues)+len(got.PhotoEstimate.UncertaintyFactors) != 0 {
			t.Errorf("left behind: %d photos, notes %q, cues %q", len(got.Photos), got.AssistNotes, got.PhotoEstimate.VisualCues)
		}
		if *got.WaistCm != 89 || got.PhotoEstimate.Low != 18 || got.PhotoEstimate.High != 21 {
			t.Errorf("the numbers went too: %+v", got)
		}
	}
}

// stuckStorage refuses to delete until told otherwise.
type stuckStorage struct {
	*memStorage
	stuck bool
}

func (s *stuckStorage) Delete(ctx context.Context, key string) error {
	if s.stuck {
		return errors.New("storage is down")
	}
	return s.memStorage.Delete(ctx, key)
}

// One photo that would not delete, as when a check is deleted, has to stay
// within reach of the next try.
func TestAPhotoThatWouldNotDeleteIsStillFound(t *testing.T) {
	pool, user := newUser(t)
	ctx := context.Background()
	store := &stuckStorage{memStorage: &memStorage{objs: map[string][]byte{}}, stuck: true}
	svc := media.NewService(media.Options{Repository: media.NewRepository(pool), Storage: store})
	u := jpeg(progresscheck.Front)
	m, err := svc.UploadProgressPhoto(ctx, user.ID, u.Filename, u.Size, u.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.DeleteOwned(ctx, user.ID, m.ID); err == nil {
		t.Fatal("a photo that could not be deleted was reported as gone")
	}
	store.stuck = false
	if err = svc.DeleteProgressPhotos(ctx, user.ID); err != nil || len(store.objs) != 0 {
		t.Errorf("after storage came back: %v, %d files left", err, len(store.objs))
	}
}

func TestDeletePhotosCanBeTriedAgain(t *testing.T) {
	pool, user := newUser(t)
	ctx := context.Background()
	store := &stuckStorage{memStorage: &memStorage{objs: map[string][]byte{}}, stuck: true}
	svc := media.NewService(media.Options{Repository: media.NewRepository(pool), Storage: store})
	for _, u := range frontAndSide() {
		if _, err := svc.UploadProgressPhoto(ctx, user.ID, u.Filename, u.Size, u.Body); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.DeleteProgressPhotos(ctx, user.ID); err == nil {
		t.Fatal("photos that could not be deleted were reported as gone")
	}
	store.stuck = false
	if err := svc.DeleteProgressPhotos(ctx, user.ID); err != nil || len(store.objs) != 0 {
		t.Errorf("second try: %v, %d files left", err, len(store.objs))
	}
}

func TestTheCoachReadsARangeNotANumber(t *testing.T) {
	f, _ := bodyFatFixture(t, usableReply)
	keptCheck(t, f)
	if _, err := f.svc.AddScan(f.ctx, f.user, progresschecks.Scan{Method: "dexa", BodyFatPct: 23.7}); err != nil {
		t.Fatal(err)
	}
	var into coach.Context
	if err := progresschecks.NewContextSource(f.svc).Collect(f.ctx, coach.ContextRequest{User: f.user}, &into); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(into.FitnessSummary, "\n")
	if !strings.Contains(all, "18 to 21%") || !strings.Contains(all, "not a measurement") {
		t.Errorf("the coach was told:\n%s", all)
	}
	if strings.Contains(all, "23.7") {
		t.Errorf("the coach was told about the scan:\n%s", all)
	}
}
