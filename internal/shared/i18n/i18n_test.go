package i18n

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The whole point of the package. A string added to English without a
// translation must fail here rather than appear in the wrong language in front
// of somebody, and a key deleted from English must not linger in three files.
func TestEveryCatalogueCoversEnglish(t *testing.T) {
	for locale, catalogue := range catalogues {
		if locale == DefaultLocale {
			continue
		}

		var missing, extra []string
		for key := range english {
			if catalogue[key] == "" {
				missing = append(missing, key)
			}
		}
		for key := range catalogue {
			if _, ok := english[key]; !ok {
				extra = append(extra, key)
			}
		}
		sort.Strings(missing)
		sort.Strings(extra)

		if len(missing) > 0 {
			t.Errorf("%s is missing %d keys:\n  %s", locale, len(missing), strings.Join(missing, "\n  "))
		}
		if len(extra) > 0 {
			t.Errorf("%s has %d keys English does not:\n  %s", locale, len(extra), strings.Join(extra, "\n  "))
		}
	}
}

// A translation that is still the English is either a real cognate or an
// oversight, and there is no way to tell them apart mechanically. This lists
// them so the count is a deliberate number somebody looked at, rather than
// drifting upward unnoticed.
func TestUntranslatedStringsAreAccountedFor(t *testing.T) {
	// Genuine cognates, per language rather than per key. A word that is
	// identical in Spanish is usually not identical in Portuguese, and a
	// key-only exemption would quietly stop checking the other three.
	//
	// Keep this short: each entry is a string nobody will notice going stale.
	allowed := map[string]map[string]bool{
		"pt-PT": {
			"crews.report.reason.spam":  true, // "spam" is borrowed unchanged
			"nav.cardio-insights.nav":   true, // "Cardio" is the everyday word here too
			"conn.tg.title":             true, // Telegram is a product name
			"nav.fitness":               true,
			"land.price.pro":            true, // the plan's name, not a word
			"land.vision.3.value":       true, // "Zero" is Portuguese for zero
			"lifedomain.fitness":        true, // same borrowing as nav.fitness
			"palette.empty.after":       true, // a full stop
			"settings.prefs.imperial":   true, // the system's name and both unit abbreviations are international
			"oauth.new.email":           true, // "Email" is the ordinary pt-PT spelling; pt-BR uses "E-mail"
			"nav.coach-insights.nav":    true, // "coaching" is borrowed unchanged, like nav.fitness
			"checkins.source.siri":      true, // Siri is a product name
			"day.live.item.checkin":     true, // the app says "check-in" in every language
			"checkins.field.stress":     true, // "stress" is the everyday pt-PT word
			"checkins.meta.stress":      true, // same borrowing as checkins.field.stress
			"exercises.category.cardio": true, // same borrowing as nav.cardio-insights.nav
			"workoutcard.minutes":       true, // "min", "kg" and "km" are the international unit symbols
			"workoutcard.volume":        true, // same unit symbol
			"workoutcard.km":            true, // same unit symbol
			"workoutcard.pr":            true, // "PR" is the lifters' word for a personal record in every language
		},
		"pt-BR": {
			"crews.report.reason.spam":  true, // "spam" is borrowed unchanged
			"nav.cardio-insights.nav":   true, // "Cardio" is the everyday word here too
			"conn.tg.title":             true, // Telegram is a product name
			"nav.fitness":               true,
			"land.price.pro":            true, // the plan's name, not a word
			"land.vision.3.value":       true, // "Zero" is Portuguese for zero
			"lifedomain.fitness":        true, // same borrowing as nav.fitness
			"palette.empty.after":       true,
			"settings.prefs.imperial":   true,
			"nav.coach-insights.nav":    true, // "coaching" is borrowed unchanged, like nav.fitness
			"checkins.source.siri":      true, // Siri is a product name
			"day.live.item.checkin":     true, // the app says "check-in" in every language
			"checkins.tags":             false,
			"exercises.category.cardio": true, // same borrowing as nav.cardio-insights.nav
			"workoutcard.minutes":       true, // "min", "kg" and "km" are the international unit symbols
			"workoutcard.volume":        true, // same unit symbol
			"workoutcard.km":            true, // same unit symbol
			"workoutcard.pr":            true, // "PR" is the lifters' word for a personal record in every language
		},
		"es": {
			"crews.report.reason.spam":  true, // "spam" is borrowed unchanged
			"crews.tab.chat":            true, // "chat" is the everyday Spanish word
			"nav.cardio-insights.nav":   true, // "Cardio" is the everyday word here too
			"conn.tg.title":             true, // Telegram is a product name
			"nav.fitness":               true,
			"palette.empty.after":       true,
			"settings.prefs.imperial":   true,
			"chat.feedback.no":          true, // "No" is "No" in Spanish
			"chat.approval.no":          true,
			"tg.confirm.no":             true,
			"lifedomain.fitness":        true, // borrowed unchanged
			"lifedomain.personal":       true, // "Personal" is spelled the same
			"land.price.pro":            true, // the plan's name, not a word
			"nav.coach-insights.nav":    true, // "coaching" is borrowed unchanged, like nav.fitness
			"checkins.source.siri":      true, // Siri is a product name
			"day.live.item.checkin":     true, // the app says "check-in" in every language
			"social.country.258":        true, // "Mozambique" is the Spanish spelling too
			"social.country.61":         true, // "Australia", same spelling
			"social.country.91":         true, // "India", same spelling
			"decisions.held.no":         true, // "No" is "No" in Spanish
			"exercises.category.cardio": true, // same borrowing as nav.cardio-insights.nav
			"workoutcard.minutes":       true, // "min", "kg" and "km" are the international unit symbols
			"workoutcard.volume":        true, // same unit symbol
			"workoutcard.km":            true, // same unit symbol
			"workoutcard.pr":            true, // "PR" is the lifters' word for a personal record in every language
		},
	}

	for locale, catalogue := range catalogues {
		if locale == DefaultLocale {
			continue
		}
		for key, en := range english {
			if allowed[locale][key] {
				continue
			}
			if catalogue[key] == en {
				t.Errorf("%s: %q is still the English %q — translate it, or add it to the allowed cognates with a reason",
					locale, key, en)
			}
		}
	}
}

// Nothing user-facing may fall through to the raw key. T returns the key when
// it cannot find anything, which is the visible-failure of last resort; this
// asserts it never fires for a key English actually defines.
func TestTranslateNeverReturnsAKeyForAKnownString(t *testing.T) {
	for l := range catalogues {
		for key := range english {
			if got := Translate(l, key); got == key && !strings.HasSuffix(key, ".after") {
				t.Errorf("locale %q, key %q: fell through to the key", l, key)
			}
		}
	}
}

// An empty context is normal — a background job or a direct component call has
// no request behind it — and must read English rather than panic.
func TestLocaleFromEmptyContextIsEnglish(t *testing.T) {
	if got := LocaleFrom(context.Background()); got != DefaultLocale {
		t.Errorf("LocaleFrom(empty) = %q, want %q", got, DefaultLocale)
	}
	if got := T(context.Background(), "palette.trigger"); got != "Search" {
		t.Errorf("T(empty, palette.trigger) = %q, want the English", got)
	}
}

// A locale this build has retired reads English rather than the key.
func TestUnknownLocaleFallsBackToEnglish(t *testing.T) {
	ctx := WithLocale(context.Background(), "kl-GL")
	if got := T(ctx, "palette.trigger"); got != "Search" {
		t.Errorf("unknown locale: T = %q, want the English", got)
	}
}

func TestTranslationsAreServedForRealLocales(t *testing.T) {
	cases := map[string]string{
		"pt-PT": "Definições",
		"pt-BR": "Configurações",
		"es":    "Ajustes",
	}
	for locale, want := range cases {
		ctx := WithLocale(context.Background(), locale)
		if got := T(ctx, "nav.settings"); got != want {
			t.Errorf("%s: nav.settings = %q, want %q", locale, got, want)
		}
	}
}

// Go reads an explicit argument index only directly before the verb: "%.0[1]f"
// works, "%[1].0f" prints "%!f(BADINDEX)" in every language. The mistake
// compiles, passes review and ships a broken number, so it is caught here.
func TestFormatIndexesSitBeforeTheVerb(t *testing.T) {
	misplaced := regexp.MustCompile(`%\[\d+\][-+# 0]*\d*\.?\d*[a-zA-Z]`)
	for locale, catalogue := range catalogues {
		for key, value := range catalogue {
			for _, m := range misplaced.FindAllString(value, -1) {
				if regexp.MustCompile(`^%\[\d+\][a-zA-Z]$`).MatchString(m) {
					continue // "%[1]s": index right before the verb, fine
				}
				t.Errorf("%s: %s: %q puts the index before a width or precision; write it as %%.0[1]f", locale, key, m)
			}
		}
	}
}

// A sentence is formatted with the same arguments in every language, so a
// translation that uses a verb English does not (or drops one English has)
// prints "%!d(BADINDEX)" or silently loses a number. Checked for the
// training statistics, whose reads are nearly all formatted: every key in
// every catalogue, with the same verbs on the same arguments as English.
func TestTrainingStatsFormatVerbsMatchEnglish(t *testing.T) {
	verb := regexp.MustCompile(`%\[\d+\][a-zA-Z]`)
	verbs := func(s string) string {
		set := map[string]bool{}
		for _, m := range verb.FindAllString(s, -1) {
			set[m] = true
		}
		out := make([]string, 0, len(set))
		for m := range set {
			out = append(out, m)
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	checked := 0
	for key, source := range english {
		if !strings.HasPrefix(key, "trainingstats.") {
			continue
		}
		checked++
		if bare := regexp.MustCompile(`%[a-zA-Z]`).FindString(strings.ReplaceAll(source, "%%", "")); bare != "" {
			t.Errorf("%s: %q has no argument index; write %%[1]%s", key, bare, bare[1:])
		}
		for locale, catalogue := range catalogues {
			translated, ok := catalogue[key]
			if !ok || translated == "" {
				t.Errorf("%s: %s is missing", locale, key)
				continue
			}
			if got, want := verbs(translated), verbs(source); got != want {
				t.Errorf("%s: %s formats [%s], English formats [%s]", locale, key, got, want)
			}
			if strings.Count(translated, "%%") != strings.Count(source, "%%") {
				t.Errorf("%s: %s has a different number of literal percent signs than English", locale, key)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no trainingstats keys found")
	}
}
