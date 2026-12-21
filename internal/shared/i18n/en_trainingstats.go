package i18n

// englishTrainingStats is the training statistics: what each chart still
// needs, and the one-line read under it. The reads are a sports scientist's:
// what the numbers say, with no cheering and no scolding.
var englishTrainingStats = map[string]string{
	"trainingstats.api.strength":                  "Strength stats could not be loaded.",
	"trainingstats.api.rep_records":               "That lift's rep records could not be loaded.",
	"trainingstats.api.body":                      "Body stats could not be loaded.",
	"trainingstats.need.lift_sessions":            "%[1]d of %[2]d %[3]s sessions in the last six weeks",
	"trainingstats.need.lift_recent":              "Train %[1]s again: no session in the last four weeks",
	"trainingstats.need.weigh_ins":                "%[1]d of %[2]d days with a weigh-in in the last two weeks",
	"trainingstats.need.weigh_in_span":            "%[1]d of %[2]d days between the first and the latest weigh-in",
	"trainingstats.lift.read.insufficient":        "%[1]d of %[2]d sessions in the last six weeks. Too few to read a trend.",
	"trainingstats.lift.read.insufficient_recent": "No session in the last four weeks, so there is no current trend to read.",
	"trainingstats.lift.read.progressing":         "Estimated max is rising about %[1]s%% a week over the last eight weeks.",
	"trainingstats.lift.read.progressing_record":  "Estimated max is rising about %[1]s%% a week, and the last session set a new best of %[2]s %[3]s.",
	"trainingstats.lift.read.holding":             "Flat over the last eight weeks, with a recent best that says it is not stuck.",
	"trainingstats.lift.read.plateau":             "Estimated max is flat over the last eight weeks and no better than a month ago.",
	"trainingstats.lift.read.plateau_stalled":     "No new best in %[1]d sessions. Estimated max is flat over the last eight weeks; the mark to beat is %[2]s %[3]s.",
	"trainingstats.lift.read.sliding":             "Estimated max is falling about %[1]s%% a week, and the last four weeks are below the four before.",
	"trainingstats.lift.read.sliding_slight":      "The best of the last four weeks is more than 3%% below the four before.",
	"trainingstats.weight.read.needs_data":        "%[1]d of %[2]d days with a weigh-in in the last two weeks. Too few to read a rate.",
	"trainingstats.weight.read.needs_span":        "The weigh-ins cover %[1]d of %[2]d days. Too short a stretch to read a rate.",
	"trainingstats.weight.read.steady":            "Trend weight is steady at about %[1]s %[2]s.",
	"trainingstats.weight.read.falling":           "Trend weight is %[1]s %[2]s, falling about %[3]s %[2]s a week.",
	"trainingstats.weight.read.falling_fast":      "Trend weight is %[1]s %[2]s, falling about %[3]s %[2]s a week. That is more than 1%% of body weight a week.",
	"trainingstats.weight.read.rising":            "Trend weight is %[1]s %[2]s, rising about %[3]s %[2]s a week.",
	"trainingstats.girth.waist":                   "Waist",
	"trainingstats.girth.hips":                    "Hips",
	"trainingstats.girth.chest":                   "Chest",
	"trainingstats.girth.thigh":                   "Thigh",
	"trainingstats.girth.arm":                     "Arm",
}
