package coach_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/fake"
	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/users"
)

func (f threadFixture) call(t *testing.T, method, path, body string, into any) int {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	f.router.ServeHTTP(rec, req)
	if into != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
	}
	return rec.Code
}

func (f threadFixture) say(t *testing.T, title string, turns ...string) uuid.UUID {
	t.Helper()
	id := newConversation(t, f.harness)
	for i, text := range turns {
		var err error
		if i%2 == 0 {
			_, err = f.convos.AppendUserMessage(context.Background(), id, text, nil)
		} else {
			_, err = f.convos.AppendModelMessage(context.Background(), id, text, nil, "m", "p", nil, conversations.Provenance{})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if title != "" {
		if _, err := f.convos.Rename(context.Background(), id, f.user.ID, title); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestTheListShowsWhatWasSaidAndHidesEmptyThreads(t *testing.T) {
	t.Parallel()
	f := newThreadFixture(t, fake.Text("unused"))
	newConversation(t, f.harness)
	unnamed := f.say(t, "", "5")
	started, err := f.convos.Get(context.Background(), unnamed, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	knee := f.say(t, "Knee pain", "It hurts", "**Rest** it for\ntwo days.")
	// The coach's own plumbing is neither the preview nor something to find.
	if _, err := f.convos.AppendToolCalls(context.Background(), knee, []ai.ToolCall{{Name: "get_exercise"}}, nil); err != nil {
		t.Fatal(err)
	}

	var got coach.ConversationList
	if code := f.call(t, http.MethodGet, "/conversations", "", &got); code != http.StatusOK {
		t.Fatalf("list = %d", code)
	}
	if len(got.Conversations) != 2 || got.NextBefore != "" {
		t.Fatalf("list = %+v, want the two threads with messages", got)
	}
	if c := got.Conversations[0]; c.ID != knee || c.Title != "Knee pain" || c.Preview != "Rest it for two days." {
		t.Errorf("first = %+v", c)
	}
	if c := got.Conversations[1]; c.ID != unnamed || c.Title != "Quick chat · "+started.CreatedAt.UTC().Format("2 Jan") || c.Preview != "5" {
		t.Errorf("second = %+v", c)
	}
}

func TestSearchingTheList(t *testing.T) {
	t.Parallel()
	f := newThreadFixture(t, fake.Text("unused"))
	long := strings.Repeat("x", 120)
	knee := f.say(t, "Knee pain", "It hurts when I run "+long)
	oats := f.say(t, "Breakfast", "100% oats?", "Yes, with milk")
	stranger, err := users.NewService(users.NewRepository(f.pool)).Register(context.Background(), users.Registration{
		Email: "stranger@north.test", PasswordHash: "$2a$12$notarealhashbutthatisfineheretestonly", DisplayName: "Else", Timezone: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := f.convos.Start(context.Background(), stranger.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.convos.AppendUserMessage(context.Background(), theirs.ID, "knee milk oats", nil); err != nil {
		t.Fatal(err)
	}

	for q, want := range map[string][]uuid.UUID{
		"KNEE": {knee}, "run": {knee}, "milk": {oats}, "100%": {oats}, "%": {oats}, "_": {}, `\`: {}, " ": {oats, knee}, "squat": {},
		// Nobody types these, and none may be an error.
		long: {knee}, "kn\x00ee": {knee}, "\xff": {oats, knee},
	} {
		var got coach.ConversationList
		if code := f.call(t, http.MethodGet, "/conversations?q="+url.QueryEscape(q), "", &got); code != http.StatusOK {
			t.Fatalf("%q = %d", q, code)
		}
		found := make([]uuid.UUID, 0, 2)
		for _, c := range got.Conversations {
			found = append(found, c.ID)
		}
		if !sameIDs(found, want) {
			t.Errorf("%q found %v, want %v", q, found, want)
		}
	}
}

// Pages meet without a gap or a repeat, also between threads touched in the
// same instant and when a new one starts in between.
func TestPagingTheList(t *testing.T) {
	t.Parallel()
	f := newThreadFixture(t, fake.Text("unused"))
	want := map[uuid.UUID]bool{}
	for i := range 7 {
		want[f.say(t, fmt.Sprintf("Thread %d", i), "hello there")] = true
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE conversations SET updated_at = date_trunc('hour', updated_at)`); err != nil {
		t.Fatal(err)
	}
	seen, path := 0, "/conversations?limit=3"
	for range 4 {
		var page coach.ConversationList
		if code := f.call(t, http.MethodGet, path, "", &page); code != http.StatusOK {
			t.Fatalf("page = %d", code)
		}
		for _, c := range page.Conversations {
			if !want[c.ID] {
				t.Errorf("%s is a repeat or a stranger", c.Title)
			}
			delete(want, c.ID)
			seen++
		}
		if page.NextBefore == "" {
			break
		}
		f.say(t, "Newer", "hello again")
		path = "/conversations?limit=3&before=" + url.QueryEscape(page.NextBefore)
	}
	if seen != 7 || len(want) != 0 {
		t.Errorf("saw %d threads, %d missing", seen, len(want))
	}
	for _, made := range []string{"nonsense", "-400000000000000000." + uuid.NewString()} {
		if code := f.call(t, http.MethodGet, "/conversations?before="+made, "", nil); code != http.StatusUnprocessableEntity {
			t.Errorf("a made-up cursor %s = %d, want 422", made, code)
		}
	}
}

func TestRenamingAThread(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newThreadFixture(t, fake.Text("unused"))
	id := f.say(t, "", "hello there")
	before, err := f.convos.Get(ctx, id, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}

	var got coach.ConversationSummary
	if code := f.call(t, http.MethodPatch, "/conversations/"+id.String(), `{"title":"  Treino de força\n "}`, &got); code != http.StatusOK || got.Title != "Treino de força" {
		t.Errorf("rename = %d, %+v", code, got)
	}
	if !got.UpdatedAt.Equal(before.UpdatedAt) {
		t.Error("renaming moved the thread in the list")
	}
	// The model's own title arrives late and loses.
	if err = f.convos.Name(ctx, id, f.user.ID, "Greeting the coach"); err != nil {
		t.Fatal(err)
	}
	if c, _ := f.convos.Get(ctx, id, f.user.ID); c.Title != "Treino de força" {
		t.Errorf("title = %q, want the typed one kept", c.Title)
	}

	for body, want := range map[string]int{
		`{"title":"   "}`:                             http.StatusUnprocessableEntity,
		`{"title":"\u200b"}`:                          http.StatusUnprocessableEntity,
		`{"title":"a\u0000b"}`:                        http.StatusOK,
		`{"title":"` + strings.Repeat("ç", 81) + `"}`: http.StatusUnprocessableEntity,
		`{"title":"` + strings.Repeat("ç", 80) + `"}`: http.StatusOK,
	} {
		if code := f.call(t, http.MethodPatch, "/conversations/"+id.String(), body, nil); code != want {
			t.Errorf("%.20s… = %d, want %d", body, code, want)
		}
	}
	if code := f.call(t, http.MethodPatch, "/conversations/"+uuid.NewString(), `{"title":"Mine"}`, nil); code != http.StatusNotFound {
		t.Errorf("somebody else's thread = %d, want 404", code)
	}
	if _, err = f.convos.Rename(ctx, id, uuid.New(), "Mine"); err == nil {
		t.Error("another account renamed the thread")
	}
}

// "5" names nothing, so the thread waits for a turn that does.
func TestAThreadIsNamedByTheFirstTurnThatSaysSomething(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var asked []string
	f := newFollowUpFixture(t, &fake.Client{Handler: func(_ context.Context, req ai.Request) (fake.Response, error) {
		if req.Model != "test-fast-model" {
			return fake.Response{Text: "The reply."}, nil
		}
		prompt := req.Messages[0].Text()
		asked = append(asked, prompt)
		if strings.Contains(prompt, "what now") {
			return fake.Response{Text: "-"}, nil
		}
		return fake.Response{Text: "Knee pain after running"}, nil
	}})
	id := newConversation(t, f.harness)
	for i, turn := range []struct{ text, want string }{{"5", ""}, {"so what now", ""}, {"my knee hurts", "Knee pain after running"}} {
		stream, err := f.coach.SendMessage(ctx, f.user, id, turn.text)
		if err != nil {
			t.Fatal(err)
		}
		closes(t, stream)
		// The title is written after the stream closes.
		if !f.background.Drain(10 * time.Second) {
			t.Fatal("the follow-ups never finished")
		}
		if c, _ := f.convos.Get(ctx, id, f.user.ID); c.Title != turn.want {
			t.Errorf("after turn %d: title %q, want %q", i+1, c.Title, turn.want)
		}
	}
	if len(asked) != 2 {
		t.Errorf("the model was asked %d times, want 2: %q names nothing", len(asked), "5")
	}
}
