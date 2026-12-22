package i18n

// englishCheckins is the daily check-in page.
var englishCheckins = map[string]string{
	"checkins.mono":    "Daily loop",
	"checkins.heading": "Check-in",
	"checkins.intro":   "Thirty seconds. Mood, energy, what went well, what was hard.",
	"checkins.saved":   "Saved for today.",

	"checkins.kpi.streak":    "Streak",
	"checkins.kpi.avgmood":   "Avg mood",
	"checkins.kpi.avgenergy": "Avg energy",
	"checkins.kpi.logged":    "Logged",
	"checkins.kpi.checkcta":  "Check in",
	// The streak and the count both carry a number, so both need a singular.
	"checkins.kpi.streak.one":  "1 day",
	"checkins.kpi.streak.many": "%[1]d days",
	"checkins.kpi.count.one":   "1 in 14d",
	"checkins.kpi.count.many":  "%[1]d in 14d",

	"checkins.mood.title":    "Mood & energy",
	"checkins.mood.desc":     "Trailing fourteen days.",
	"checkins.mood.empty":    "No check-ins yet in this window.",
	"checkins.heatmap.title": "Mood heatmap",
	"checkins.heatmap.desc":  "Days you checked in, coloured by mood.",

	"checkins.recent": "Recent",
	"checkins.edit":   "Edit today's check-in",
	"checkins.back":   "Back to dashboard",

	"checkins.today": "Today",
	"checkins.first": "Your first check-in. Thirty seconds. Rumosol will remember this.",
	"checkins.again": "Same-day edits replace the earlier entry. One reflection per day.",

	"checkins.q.mood":   "How is your mood?",
	"checkins.q.energy": "How is your energy?",
	"checkins.q.wins":   "What went well?",
	"checkins.q.hard":   "What was hard?",
	"checkins.q.notes":  "Anything else?",

	"checkins.ph.wins":  "Optional. A small win counts.",
	"checkins.ph.hard":  "Optional.",
	"checkins.ph.notes": "Optional notes for your coach.",

	"checkins.goal":      "Related goal (optional)",
	"checkins.goal.none": "None",

	"checkins.field.mood":   "Mood",
	"checkins.field.energy": "Energy",
	"checkins.step.wins":    "Wins",
	"checkins.step.hard":    "Hard",
	"checkins.step.notes":   "Notes",

	"checkins.nav.back": "Back",
	"checkins.nav.next": "Next",
	"checkins.nav.save": "Save check-in",

	// Screen-reader only. The scale runs 1–5 and the number is not the same
	// word order in every language, so both take explicit indexes.
	"checkins.scale.legend": "%[1]s on a scale of 1 to 5",
	"checkins.scale.option": "%[1]s %[2]d of 5",
	"checkins.scale.low":    "Low",
	"checkins.scale.high":   "High",

	// Optional extras on the energy and notes panes.
	"checkins.q.stress":     "How stressed are you?",
	"checkins.q.sleep":      "How did you sleep?",
	"checkins.field.stress": "Stress",
	"checkins.field.sleep":  "Sleep quality",
	"checkins.scale.skip":   "Skip",
	"checkins.tags":         "Tags (optional)",
	"checkins.ph.tags":      "Comma-separated, e.g. travel, sick",

	// History metadata. Times are HH:MM in the reader's zone.
	"checkins.meta.at":     "Logged %[1]s",
	"checkins.meta.edited": "edited %[1]s",
	"checkins.meta.stress": "stress %[1]d/5",
	"checkins.meta.sleep":  "sleep %[1]d/5",

	// Where an entry came from.
	"checkins.source.web":     "Web",
	"checkins.source.ios":     "iPhone app",
	"checkins.source.siri":    "Siri",
	"checkins.source.coach":   "Coach chat",
	"checkins.source.mcp":     "AI assistant",
	"checkins.source.capture": "Quick capture",

	"checkins.heatmap.empty":     "Check in to see your pattern.",
	"checkins.logged":            "Logged",
	"checkins.related":           "Related: %[1]s",
	"checkins.streak.saved.one":  "1-day streak. Same time tomorrow.",
	"checkins.streak.saved.many": "%[1]d-day streak. Same time tomorrow.",
	"checkins.meta.moodenergy":   "Mood %[1]d/5 · energy %[2]d/5",
	"checkins.label":             "%[1]s — mood %[2]d · energy %[3]d",
	// The coach's note under a saved check-in, when it names a pattern.
	"checkins.reply.pattern": "Pattern unlocked",
	// The run under a saved check-in: rest days said plainly, a new run named
	// against the best one, and the week, where a past empty day is "no
	// check-in", never missed.
	"checkins.streak.newrun":   "Day one of a new run. Your best is %[1]d days.",
	"checkins.rests.used.one":  "1 rest day used",
	"checkins.rests.used.many": "%[1]d rest days used",
	"checkins.rests.held.one":  "1 rest day in hand",
	"checkins.rests.held.many": "%[1]d rest days in hand",
	"checkins.week.label":      "This week",
	"checkins.week.perfect":    "Perfect week so far",
	"checkins.week.checked":    "checked in",
	"checkins.week.rest":       "rest day",
	"checkins.week.none":       "no check-in",
	"checkins.week.today":      "today",
	"checkins.week.upcoming":   "still to come",
}
