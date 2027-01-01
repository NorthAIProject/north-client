package workouts_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NorthAIProject/north-client/internal/auth"
	"github.com/NorthAIProject/north-client/internal/shared/echox"
	"github.com/NorthAIProject/north-client/internal/shared/i18n"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// Over HTTP, today is the machine's own, so this only asks for what is true
// on any day: today's session can be skipped and put back, and a refusal is a
// 422 in the person's language.
func TestSkippingOverTheAPI(t *testing.T) {
	f := newWeekFixture(t)
	e := echox.New(echox.Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	workouts.NewAPI(f.svc).Register(e.Group("/api/v1"))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		ctx := i18n.WithLocale(auth.ContextWithUser(req.Context(), f.user), "pt-PT")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req.WithContext(ctx))
		return rec
	}
	today := time.Now().In(f.user.Location()).Weekday().String()
	stateToday := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		var week workouts.TrainingWeek
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &week); err != nil {
			t.Fatal(err)
		}
		for _, s := range week.Sessions {
			if s.Weekday == today {
				return s.State
			}
		}
		return "no session"
	}

	if got := stateToday(call(http.MethodPut, "/training/week", `{"weekdays":["`+today+`"]}`)); got != "planned" {
		t.Errorf("today = %s, want planned", got)
	}
	if got := stateToday(call(http.MethodPost, "/training/week/sessions/"+today+"/skip", "")); got != "skipped" {
		t.Errorf("today = %s, want skipped", got)
	}
	if got := stateToday(call(http.MethodPost, "/training/week/sessions/"+today+"/undo", "")); got != "planned" {
		t.Errorf("today = %s, want planned again", got)
	}

	rec := call(http.MethodPost, "/training/week/sessions/"+today+"/move", `{"to":"`+today+`"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Esse dia já tem uma sessão.") {
		t.Errorf("moving onto itself = %d %s, want a 422 in Portuguese", rec.Code, rec.Body)
	}

	rec = call(http.MethodPatch, "/training/plans/"+f.upperLower.ID.String(), `{"name":"Winter block","days":[{"dayIndex":0,"focus":"Push"}]}`)
	var detail workouts.PlanDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", rec.Code, rec.Body)
	}
	if detail.Name != "Winter block" || detail.Days[0].Focus != "Push" || detail.WeekNumber != 1 || !detail.Active {
		t.Errorf("renamed plan = %+v", detail)
	}
	// The version it was renamed from is stale now, and says so.
	if rec = call(http.MethodPatch, "/training/plans/"+f.upperLower.ID.String(), `{"name":"Again"}`); rec.Code != http.StatusConflict {
		t.Errorf("a stale rename = %d, want 409", rec.Code)
	}
}
