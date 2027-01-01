package progresschecks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/progresschecks"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	"github.com/NorthAIProject/north-client/internal/quota"
	"github.com/NorthAIProject/north-client/internal/shared/database/testdb"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/users"
)

const (
	usableReply = `{"quality_status":"usable","rejection_reasons":[],"retake_tips":[],"lighting_bias":"neutral",` +
		`"visual_cues":["Waist outline visible."],"uncertainty_factors":["Two photos only."],` +
		`"bf_low_pct":18,"bf_high_pct":21,"confidence":"moderate"}`
	rejectedReply = `{"quality_status":"rejected","rejection_reasons":["loose_clothing"],"retake_tips":["Wear fitted clothing."],` +
		`"lighting_bias":"neutral","visual_cues":[],"uncertainty_factors":[],"bf_low_pct":0,"bf_high_pct":0,"confidence":"low"}`
	pointReply = `{"quality_status":"usable","rejection_reasons":[],"retake_tips":[],"lighting_bias":"neutral",` +
		`"visual_cues":[],"uncertainty_factors":[],"bf_low_pct":20,"bf_high_pct":20,"confidence":"moderate"}`
)

// bodyFatFixture is someone who may have photos read, and the model reading
// them.
func bodyFatFixture(t *testing.T, replies ...string) (*fixture, *stubClient) {
	t.Helper()
	f := newFixture(t)
	f.recordBaseline(t)
	app := &stubClient{name: "anthropic", replies: replies}
	f.svc.WithAssist(progresschecks.NewAssist(nil, app)).WithBodyFatPhotos(true)
	return f, app
}

func frontAndSide() []progresschecks.PhotoUpload {
	return []progresschecks.PhotoUpload{jpeg(progresscheck.Front), jpeg(progresscheck.Side)}
}

func TestReadBodyFatThenSaveWithoutKeepingPhotos(t *testing.T) {
	f, app := bodyFatFixture(t, usableReply)
	// An earlier taped check, which the model must not hear about.
	if _, err := f.svc.Save(f.ctx, f.user, progresschecks.Input{
		MeasuredOn:   date(2026, 10, 1),
		Measurements: progresscheck.Measurements{WaistCm: ptr(91.7), NeckCm: ptr(38.3)},
		Setup:        progresscheck.Setup{Profile: bodycomp.Male},
	}, nil); err != nil {
		t.Fatalf("earlier check: %v", err)
	}

	got, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{
		HeightCm: ptr(182), WeightKg: ptr(97), Profile: bodycomp.Male, Pose: progresscheck.Relaxed,
	}, frontAndSide())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.Estimate == nil || got.Estimate.Low != 18 || got.Estimate.High != 21 || got.Estimate.Provider != "Anthropic (Claude)" {
		t.Fatalf("estimate = %+v", got.Estimate)
	}
	if len(f.store.objs) != 0 {
		t.Errorf("a reading stored %d photos", len(f.store.objs))
	}

	req := app.reqs[0]
	if countImages(req) != 2 || req.Temperature != nil {
		t.Errorf("sent %d images, temperature %v", countImages(req), req.Temperature)
	}
	sent := allText(req)
	for _, want := range []string{`"height_cm":182`, `"weight_kg":97`, `"equation_profile":"male"`, `"pose_state":"relaxed"`, `"photo_angles":["front","side"]`} {
		if !strings.Contains(sent, want) {
			t.Errorf("request lacks %s:\n%s", want, sent)
		}
	}
	for _, leak := range []string{"91.7", "38.3", "waist", "neck", "tape"} {
		if strings.Contains(strings.ToLower(sent), leak) {
			t.Errorf("the reading saw the tape (%q):\n%s", leak, sent)
		}
	}

	// The form says flexed by now; the photos were read relaxed.
	saved, err := f.svc.Save(f.ctx, f.user, progresschecks.Input{
		Measurements: progresscheck.Measurements{WeightKg: ptr(97), WaistCm: ptr(89), NeckCm: ptr(39.5)},
		Setup: progresscheck.Setup{
			HeightCm: ptr(182), Profile: bodycomp.Male, Pose: progresscheck.Flexed, Estimated: []string{},
		},
		PhotoEstimateID: &got.Estimate.ID,
	}, nil)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if len(f.store.objs) != 0 || len(saved.Photos) != 0 {
		t.Errorf("photos were kept: %d objects, %d rows", len(f.store.objs), len(saved.Photos))
	}

	checks, err := f.svc.List(f.ctx, f.user, 0)
	if err != nil || len(checks) != 2 {
		t.Fatalf("list: %d checks, %v", len(checks), err)
	}
	if checks[1].PhotoEstimate != nil {
		t.Error("the earlier check was given the estimate too")
	}
	for name, c := range map[string]progresschecks.Check{"saved": saved, "listed": checks[0]} {
		if c.PhotoEstimate == nil || c.PhotoEstimate.ID != got.Estimate.ID || c.Pose != progresscheck.Relaxed {
			t.Errorf("%s: estimate %+v, pose %q", name, c.PhotoEstimate, c.Pose)
			continue
		}
		fat := progresschecks.Compose(c, progresschecks.Facts{BornOn: date(1990, 1, 1)}).Fat
		if fat == nil || fat.Source != bodycomp.SourceHybrid || fat.Confidence != bodycomp.ModerateHigh || fat.Low != 18 || fat.High != 21 {
			t.Errorf("%s: body fat = %+v", name, fat)
		}
	}
}

func TestReadBodyFatRejectedKeepsNothing(t *testing.T) {
	f, app := bodyFatFixture(t, rejectedReply)
	got, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.Estimate != nil || got.Rejection == nil || got.Rejection.Tips[0] != "Wear fitted clothing." {
		t.Errorf("got %+v, %+v", got.Estimate, got.Rejection)
	}
	if app.calls() != 1 {
		t.Errorf("asked %d times: refusing is an answer", app.calls())
	}
}

func TestReadBodyFatAsksOnceMoreForARange(t *testing.T) {
	f, app := bodyFatFixture(t, pointReply, usableReply)
	got, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide())
	if err != nil || got.Estimate == nil {
		t.Fatalf("read: %+v, %v", got, err)
	}
	if app.calls() != 2 || !strings.Contains(allText(app.reqs[1]), "must be below") {
		t.Errorf("asked %d times; the retry should say what was wrong", app.calls())
	}

	f, app = bodyFatFixture(t, pointReply)
	if _, err = f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide()); !apperr.Is(err, apperr.ErrUnavailable) {
		t.Errorf("two bad answers: err = %v, want unavailable", err)
	}
	if app.calls() != 2 {
		t.Errorf("asked %d times, want 2", app.calls())
	}
}

func TestReadBodyFatRefusals(t *testing.T) {
	f, app := bodyFatFixture(t, usableReply)

	f.svc.WithBodyFatPhotos(false)
	if reason, _ := f.svc.BodyFatUnavailable(f.ctx, f.user); reason != progresschecks.BodyFatOff {
		t.Errorf("switched off: reason %q", reason)
	}
	if _, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide()); !apperr.Is(err, apperr.ErrUnavailable) {
		t.Errorf("switched off: err = %v", err)
	}
	f.svc.WithBodyFatPhotos(true)

	if _, err := f.bio.Record(f.ctx, f.user.ID, biometrics.Input{
		WeightKg: 60, HeightCm: 170, DateOfBirth: date(2008, 10, 16), Sex: "female",
	}); err != nil {
		t.Fatal(err)
	}
	if reason, _ := f.svc.BodyFatUnavailable(f.ctx, f.user); reason != progresschecks.Under18 {
		t.Errorf("a day short of 18: reason %q", reason)
	}
	if _, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide()); !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("under 18: err = %v", err)
	}
	if app.calls() != 0 {
		t.Errorf("photos were sent %d times for someone who was refused", app.calls())
	}
}

func TestReadBodyFatNeedsABirthDate(t *testing.T) {
	f := newFixture(t)
	app := &stubClient{name: "anthropic", replies: []string{usableReply}}
	f.svc.WithAssist(progresschecks.NewAssist(nil, app)).WithBodyFatPhotos(true)
	if reason, err := f.svc.BodyFatUnavailable(f.ctx, f.user); err != nil || reason != progresschecks.NoBirthDate {
		t.Errorf("reason %q, %v", reason, err)
	}
	if _, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide()); !apperr.Is(err, apperr.ErrValidation) || app.calls() != 0 {
		t.Errorf("err = %v after %d calls", err, app.calls())
	}
}

func TestAPhotoEstimateIsSavedOnceByItsOwner(t *testing.T) {
	f, _ := bodyFatFixture(t, usableReply)
	got, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide())
	if err != nil {
		t.Fatal(err)
	}

	stranger := users.User{ID: uuid.New(), Timezone: "Europe/Lisbon"}
	in := progresschecks.Input{PhotoEstimateID: &got.Estimate.ID}
	if _, err = f.svc.Save(f.ctx, stranger, in, nil); !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("someone else's estimate: err = %v", err)
	}
	// The estimate is enough for a check on its own.
	if _, err = f.svc.Save(f.ctx, f.user, in, nil); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err = f.svc.Save(f.ctx, f.user, in, frontAndSide()); !apperr.Is(err, apperr.ErrValidation) {
		t.Errorf("used twice: err = %v", err)
	}
	if len(f.store.objs) != 0 {
		t.Errorf("a refused save left %d photos", len(f.store.objs))
	}
}

// Photos are of today, so their reading cannot be put on an older check.
func TestAPhotoEstimateBelongsToTheDayItWasRead(t *testing.T) {
	f, _ := bodyFatFixture(t, usableReply)
	got, err := f.svc.ReadBodyFat(f.ctx, f.user, progresschecks.BodyFatSetup{}, frontAndSide())
	if err != nil {
		t.Fatal(err)
	}
	in := progresschecks.Input{PhotoEstimateID: &got.Estimate.ID, MeasuredOn: date(2025, 1, 1)}
	_, err = f.svc.Save(f.ctx, f.user, in, frontAndSide())
	var fe apperr.FieldErrors
	if !errors.As(err, &fe) || fe.Messages()["measured_on"] == "" {
		t.Errorf("saved onto last year: err = %v", err)
	}
	if len(f.store.objs) != 0 {
		t.Errorf("a refused save left %d photos", len(f.store.objs))
	}
	// The refusal did not use it up, and with no pose given it was read as relaxed.
	in.MeasuredOn = time.Time{}
	saved, err := f.svc.Save(f.ctx, f.user, in, nil)
	if err != nil || saved.Pose != progresscheck.Relaxed {
		t.Errorf("save today: pose %q, %v", saved.Pose, err)
	}
}

// An estimate nobody saved goes on that person's next reading; a saved one and
// a fresh one stay.
func TestAbandonedEstimatesAreRemoved(t *testing.T) {
	pool := testdb.New(t)
	repo := progresschecks.NewRepository(pool)
	ctx := context.Background()
	user, err := users.NewService(users.NewRepository(pool)).Register(ctx, users.Registration{
		Email: "stale@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly",
		DisplayName: "Fernando", Timezone: "Europe/Lisbon",
	})
	if err != nil {
		t.Fatal(err)
	}
	keep := func() uuid.UUID {
		e, createErr := repo.CreatePhotoEstimate(ctx, user.ID, goldenPhotoEstimate())
		if createErr != nil {
			t.Fatal(createErr)
		}
		return e.ID
	}
	abandoned, saved := keep(), keep()
	check, err := repo.Create(ctx, user.ID, progresschecks.Input{
		MeasuredOn: date(2026, 10, 15), Source: progresscheck.SourceManual, PhotoEstimateID: &saved,
	}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE progress_photo_estimates SET created_at = now() - interval '25 hours'"); err != nil {
		t.Fatal(err)
	}
	// Out of reach already, though only the next reading deletes it.
	if _, err = repo.UnsavedPhotoEstimate(ctx, abandoned, user.ID); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("a day-old estimate: err = %v, want not found", err)
	}
	fresh := keep()

	if _, err = repo.UnsavedPhotoEstimate(ctx, abandoned, user.ID); !apperr.Is(err, apperr.ErrNotFound) {
		t.Errorf("abandoned estimate: err = %v, want not found", err)
	}
	if _, err = repo.UnsavedPhotoEstimate(ctx, fresh, user.ID); err != nil {
		t.Errorf("fresh estimate: %v", err)
	}
	if got, getErr := repo.Get(ctx, check.ID, user.ID); getErr != nil || got.PhotoEstimate == nil {
		t.Errorf("saved estimate: %+v, %v", got.PhotoEstimate, getErr)
	}
}

// The upload as a client sends it: a JSON part and photo parts.
func TestBodyFatUpload(t *testing.T) {
	f, app := bodyFatFixture(t, usableReply)
	e := echox.New(echox.Config{})
	free := quota.NewService(nil, quota.NewLimits(nil, nil), func(context.Context) (quota.Identity, bool) {
		return quota.Identity{UserID: f.user.ID}, true
	})
	progresschecks.NewAPI(f.svc, nil, free).RegisterUploads(e.Group(""))

	post := func(setup string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if err := form.WriteField("setup", setup); err != nil {
			t.Fatal(err)
		}
		for _, u := range frontAndSide() {
			part, err := form.CreateFormFile(string(u.Pose), u.Filename)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = io.Copy(part, u.Body); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/progress/checks/body-fat", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req.WithContext(auth.ContextWithUser(f.ctx, f.user)))
		return rec
	}

	rec := post(`{"heightCm":182,"poseState":"flexed"}`)
	var got progresschecks.BodyFatResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d, %v: %s", rec.Code, err, rec.Body)
	}
	if got.Status != "limited" || got.Estimate == nil || got.Estimate.High-got.Estimate.Low != 6 || got.Estimate.PhotoCount != 2 {
		t.Errorf("flexed photos gave %+v, %+v", got, got.Estimate)
	}

	// A tape number sent along is refused, not quietly dropped.
	if rec = post(`{"waistCm":89}`); rec.Code == http.StatusOK || app.calls() != 1 {
		t.Errorf("a tape measurement was accepted: status %d, %d calls", rec.Code, app.calls())
	}

	// Something to fix must not read like the model being down.
	if rec = post(`{"heightCm":20}`); rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), "right now") {
		t.Errorf("an impossible height: status %d, %s", rec.Code, rec.Body)
	}
}
