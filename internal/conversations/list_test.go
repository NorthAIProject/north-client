package conversations

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOnlyAMessageWithWordsCanNameAThread(t *testing.T) {
	t.Parallel()
	for message, want := range map[string]bool{
		"5": false, "ß": false, "": false, "anything": false, "ok": false, "??? 12 kg": false, "😀 😀": false,
		"Knee pain after running": true, "dor no joelho": true, "¿Qué ceno?": true, "5x5 or 3x8?": false,
	} {
		if got := Nameable(message); got != want {
			t.Errorf("Nameable(%q) = %v, want %v", message, got, want)
		}
	}
}

func TestATitleIsAShortPhraseAboutTheSubject(t *testing.T) {
	t.Parallel()
	for reply, want := range map[string]string{
		"Knee pain after running":               "Knee pain after running",
		" \"Dor no joelho ao correr\"\n":        "Dor no joelho ao correr",
		"**Plan for Porto.**":                   "Plan for Porto",
		"Squats":                                "Squats",
		"-":                                     "",
		"":                                      "",
		"5":                                     "",
		"Single character input":                "",
		"Unclear message":                       "",
		"Saudação inicial":                      "",
		"Title: knee\nIt is about a knee":       "",
		"The person is asking about their knee": "",
		"The user asks about knees":             "",
		"I cannot help with that":               "",
		"Sure! Leg day plan":                    "",
		"Title: Knee pain":                      "Knee pain",
		"- Knee pain":                           "Knee pain",
		"Entrada en calor":                      "Entrada en calor",
		"Protein input per day":                 "Protein input per day",
		"Crew message notifications":            "Crew message notifications",
		"Iron intake":                           "Iron intake",
		strings.Repeat("a", 81):                 "",
	} {
		got, ok := titleFrom(reply)
		if got != want || ok != (want != "") {
			t.Errorf("titleFrom(%q) = %q, %v; want %q", reply, got, ok, want)
		}
	}
}

func TestAMessageWorthNamingAfter(t *testing.T) {
	t.Parallel()
	for message, want := range map[string]bool{
		"5": false, "ß": false, "anything": false, "[photo: IMG_1234.jpg]": false, "[photo]": false,
		"my knee hurts": true, "[photo: IMG_1234.jpg] is my form okay?": true,
	} {
		if got := Nameable(message); got != want {
			t.Errorf("Nameable(%q) = %v, want %v", message, got, want)
		}
	}
}

func TestAPreviewIsOnePlainLine(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"## Plan\n\n- **Squat** 3x8\n- Row":                "Plan Squat 3x8 Row",
		"See [the plan](/app/training/1), then\n1. `rest`": "See the plan, then rest",
		"2 * 3 and snake_case stay":                        "2 * 3 and snake_case stay",
		strings.Repeat("ã", 141):                           strings.Repeat("ã", 139) + "…",
	} {
		if got := Preview(text); got != want {
			t.Errorf("Preview(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestACursorReadsBack(t *testing.T) {
	t.Parallel()
	want := Cursor{At: time.UnixMicro(1_767_225_600_123_456), ID: uuid.New()}
	got, err := ParseCursor(want.String())
	if err != nil || !got.At.Equal(want.At) || got.ID != want.ID {
		t.Errorf("read back %+v, %v; want %+v", got, err, want)
	}
	for _, bad := range []string{"x", "1", "1.x", want.ID.String(), "-400000000000000000." + want.ID.String()} {
		if _, err := ParseCursor(bad); err == nil {
			t.Errorf("%q was read as a cursor", bad)
		}
	}
}
