// Package export writes everything Khepri knows about a person as a folder of
// plain text they can take anywhere.
//
// Its own package rather than a method on any one slice, because it is the only
// thing in Khepri that legitimately reads across all of them — memories,
// documents, and conversations — and putting it inside one would make that
// slice import its peers for a reason unrelated to what it does.
package export

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/crews/crew"
	"github.com/NorthAIProject/north-client/internal/documents"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/medications/medication"
	"github.com/NorthAIProject/north-client/internal/memories"
	"github.com/NorthAIProject/north-client/internal/progresschecks/bodycomp"
	"github.com/NorthAIProject/north-client/internal/progresschecks/progresscheck"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/social/friend"
	"github.com/NorthAIProject/north-client/internal/users"
)

// conversationLimit bounds how many conversations one export covers. High
// enough that no real account is truncated.
const conversationLimit = 5000

// checkInLimit bounds the check-ins one export covers, for the same reason and
// with more headroom: a check-in is a daily habit, so five thousand is over a
// decade of them.
const checkInLimit = 5000

// Exporter writes everything Khepri knows about a person as a zip of Markdown
// and their own original files.
//
// This is the answer to the question worth asking of any system that keeps your
// knowledge: can you delete it tomorrow and still have what you put in. Nothing
// here is a proprietary format — the notes come out as the Markdown they went
// in as, and the derived parts (chunks, the search index) are deliberately
// absent, because they are rebuildable and are not yours in any meaningful way.
type Exporter struct {
	documents     *documents.Service
	memories      *memories.Service
	conversations *conversations.Service
	goals         *goals.Service
	checkIns      *checkins.Service
	storage       documents.Storage
	friends       Friends
	medications   Medications
	progress      ProgressChecks
	crewMessages  CrewMessages
}

// CrewMessages is what a person posted in their crews. crews.Service
// satisfies it; nil leaves crews/messages.json out.
type CrewMessages interface {
	AuthoredBy(ctx context.Context, userID uuid.UUID) ([]crew.ExportedMessage, error)
}

// ProgressChecks is every progress check and its photos as an export needs
// them. progresschecks.Service satisfies it; nil leaves them out.
type ProgressChecks interface {
	History(ctx context.Context, user users.User) ([]progresscheck.Check, error)
	PhotoBytes(ctx context.Context, user users.User, mediaID uuid.UUID) (string, []byte, error)
	SavedComparison(ctx context.Context, user users.User) (cmp progresscheck.Comparison, stale, ok bool, err error)
	BodyFat(ctx context.Context, user users.User, checks []progresscheck.Check) (map[uuid.UUID]bodycomp.Fat, error)
	Scans(ctx context.Context, user users.User) ([]progresscheck.Scan, error)
}

// Medications is every medication and dose as an export needs them.
// medications.Service satisfies it; nil leaves medications.md out.
type Medications interface {
	History(ctx context.Context, user users.User) ([]medication.Medication, []medication.Dose, error)
}

// Friends is the social graph as an export needs it. social.Service
// satisfies it; nil leaves friends.md out.
type Friends interface {
	Overview(ctx context.Context, userID uuid.UUID) (friend.Overview, error)
}

// Options names what an export reads. A struct rather than six positional
// arguments: the list grows every time Khepri learns to keep something new, and
// six services of similar shape in a row is an easy thing to get subtly wrong.
type Options struct {
	Documents     *documents.Service
	Memories      *memories.Service
	Conversations *conversations.Service
	Goals         *goals.Service
	CheckIns      *checkins.Service
	Storage       documents.Storage
	Friends       Friends
	Medications   Medications
	Progress      ProgressChecks
	CrewMessages  CrewMessages
}

func NewExporter(o Options) *Exporter {
	return &Exporter{
		documents:     o.Documents,
		memories:      o.Memories,
		conversations: o.Conversations,
		goals:         o.Goals,
		checkIns:      o.CheckIns,
		storage:       o.Storage,
		friends:       o.Friends,
		medications:   o.Medications,
		progress:      o.Progress,
		crewMessages:  o.CrewMessages,
	}
}

// WriteZip streams the archive.
//
// Streamed rather than assembled: a person with years of history should not
// wait for the whole thing to be built in memory first, and the server should
// not hold it there.
//
// A failure part-way cannot be reported as a status code — the header is long
// gone — so problems with one section are written into the archive as a note
// rather than abandoning the rest. Half an export plus an explanation beats a
// truncated file with no clue why.
func (e *Exporter) WriteZip(ctx context.Context, user users.User, w io.Writer) error {
	zw := zip.NewWriter(w)
	defer func() { _ = zw.Close() }()

	if err := e.writeManifest(zw, user); err != nil {
		return err
	}
	if err := e.writeReadme(zw, user); err != nil {
		return err
	}

	var problems []string

	if err := e.writeProfile(zw, user); err != nil {
		problems = append(problems, "profile: "+err.Error())
	}
	if err := e.writeGoals(ctx, zw, user); err != nil {
		problems = append(problems, "goals: "+err.Error())
	}
	if err := e.writeCheckIns(ctx, zw, user); err != nil {
		problems = append(problems, "check-ins: "+err.Error())
	}
	if err := e.writeMemories(ctx, zw, user); err != nil {
		problems = append(problems, "profile facts: "+err.Error())
	}
	if err := e.writeDocuments(ctx, zw, user); err != nil {
		problems = append(problems, "documents: "+err.Error())
	}
	if err := e.writeConversations(ctx, zw, user); err != nil {
		problems = append(problems, "conversations: "+err.Error())
	}
	if err := e.writeFriends(ctx, zw, user); err != nil {
		problems = append(problems, "friends: "+err.Error())
	}
	if err := e.writeMedications(ctx, zw, user); err != nil {
		problems = append(problems, "medications: "+err.Error())
	}
	if err := e.writeProgressChecks(ctx, zw, user); err != nil {
		problems = append(problems, "progress checks: "+err.Error())
	}
	if err := e.writeCrewMessages(ctx, zw, user); err != nil {
		problems = append(problems, "crew messages: "+err.Error())
	}

	if len(problems) > 0 {
		if err := writeFile(zw, "INCOMPLETE.txt", strings.Join(append(
			[]string{"Some parts of this export could not be written:", ""},
			problems...), "\n")+"\n"); err != nil {
			return err
		}
	}

	return zw.Close()
}

func (e *Exporter) writeManifest(zw *zip.Writer, user users.User) error {
	manifest := map[string]any{
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"account":     user.Email,
		"contents": []string{
			"profile.md — your account as Rumosol holds it",
			"goals.md — what you set out to do, open and closed",
			"check-ins.md — how the days went, newest first",
			"memories.md — the facts Rumosol was told it may use",
			"documents/ — your notes and uploads, unchanged",
			"conversations/ — one Markdown file per conversation",
			"friends.md — your handle, who you follow, who follows you, who you blocked",
			"medications.md — what you take, on what schedule, and every dose you logged",
			"progress-checks.md and progress-photos/ — your measurements and the photos taken with them",
			"crews/messages.json — what you posted in your crews' channels, except what you deleted",
		},
		"not_included": []string{
			"the search index and the passages derived from your documents; " +
				"both are rebuilt from the files here and are not yours to keep",
		},
	}

	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return apperr.Wrap(err, "encode export manifest")
	}
	return writeFile(zw, "manifest.json", string(body)+"\n")
}

func (e *Exporter) writeReadme(zw *zip.Writer, user users.User) error {
	return writeFile(zw, "README.md", fmt.Sprintf(`# What Rumosol knows about %s

Everything in this archive is plain text. It opens in any editor, and it stays
readable whether or not Rumosol exists.

- `+"`profile.md`"+` — your account: name, email, timezone, how you asked to be coached.
- `+"`goals.md`"+` — everything you set out to do, including the ones you stopped.
- `+"`check-ins.md`"+` — every day you logged, newest first.
- `+"`memories.md`"+` — the durable facts Rumosol was told it may use in coaching.
- `+"`documents/`"+` — your notes and uploaded files, exactly as you gave them.
- `+"`conversations/`"+` — one file per conversation, oldest message first.
- `+"`medications.md`"+` — what you take and every dose you logged, stopped ones included.
- `+"`progress-checks.md`"+` and `+"`progress-photos/`"+` — your measurements, and the photos taken with them.

The search index is not here on purpose. It is built from the files above and
can be rebuilt from them, so it is Rumosol's working state rather than anything
of yours.

Exported %s.
`, user.DisplayName, time.Now().UTC().Format("2 January 2006")))
}

// writeProfile is the account itself: who Khepri thinks you are.
//
// No query behind it — every field is already on the user the caller is
// exporting for. It is here because an archive of everything Khepri holds that
// omitted the record at the centre of it would be a strange kind of everything.
func (e *Exporter) writeProfile(zw *zip.Writer, user users.User) error {
	var b strings.Builder
	b.WriteString("# Your account\n\n")

	fmt.Fprintf(&b, "- **Name** — %s\n", user.DisplayName)
	fmt.Fprintf(&b, "- **Email** — %s\n", user.Email)
	fmt.Fprintf(&b, "- **Timezone** — %s\n", user.Timezone)
	if style := strings.TrimSpace(user.CoachingStyle); style != "" {
		fmt.Fprintf(&b, "- **How you asked to be coached** — %s\n", style)
	}
	fmt.Fprintf(&b, "- **Joined** — %s\n", user.CreatedAt.Format("2 January 2006"))
	if user.OnboardedAt != nil {
		fmt.Fprintf(&b, "- **Finished setting up** — %s\n", user.OnboardedAt.Format("2 January 2006"))
	}

	return writeFile(zw, "profile.md", b.String())
}

func (e *Exporter) writeGoals(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.goals == nil {
		return nil
	}

	list, err := e.goals.List(ctx, user.ID)
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("# What you are working toward\n\n")
	if len(list) == 0 {
		b.WriteString("Nothing recorded yet.\n")
		return writeFile(zw, "goals.md", b.String())
	}

	// Closed goals are kept rather than filtered. A goal you abandoned is part
	// of the record of what you tried, and an export that quietly dropped it
	// would be telling a tidier story than the one that happened.
	for _, g := range list {
		fmt.Fprintf(&b, "## %s\n\n", g.Title)
		fmt.Fprintf(&b, "_%s · %s", g.Category, g.Status)
		if !g.TargetDate.IsZero() {
			fmt.Fprintf(&b, " · target %s", g.TargetDate.Format("2 Jan 2006"))
		}
		fmt.Fprintf(&b, " · started %s_\n\n", g.CreatedAt.Format("2 Jan 2006"))

		if m := strings.TrimSpace(g.Motivation); m != "" {
			fmt.Fprintf(&b, "**Why it matters:** %s\n\n", m)
		}
		if s := strings.TrimSpace(g.Success); s != "" {
			fmt.Fprintf(&b, "**How you would know:** %s\n\n", s)
		}
		if g.MilestoneTotal > 0 {
			fmt.Fprintf(&b, "Milestones: %d of %d done.\n\n", g.MilestoneDone, g.MilestoneTotal)
		}
	}

	return writeFile(zw, "goals.md", b.String())
}

func (e *Exporter) writeCheckIns(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.checkIns == nil {
		return nil
	}

	list, err := e.checkIns.List(ctx, user.ID, checkInLimit)
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("# How the days went\n\n")
	if len(list) == 0 {
		b.WriteString("Nothing recorded yet.\n")
		return writeFile(zw, "check-ins.md", b.String())
	}

	for _, c := range list {
		fmt.Fprintf(&b, "## %s\n\n", c.LocalDate.Format("Monday 2 January 2006"))
		fmt.Fprintf(&b, "Mood %d/5 · energy %d/5\n\n", c.Mood, c.Energy)

		if wins := strings.TrimSpace(c.Wins); wins != "" {
			fmt.Fprintf(&b, "**Went well:** %s\n\n", wins)
		}
		if ch := strings.TrimSpace(c.Challenges); ch != "" {
			fmt.Fprintf(&b, "**Was hard:** %s\n\n", ch)
		}
		if notes := strings.TrimSpace(c.Notes); notes != "" {
			fmt.Fprintf(&b, "%s\n\n", notes)
		}
		if title := strings.TrimSpace(c.RelatedGoalTitle); title != "" {
			fmt.Fprintf(&b, "_Against: %s_\n\n", title)
		}
	}

	return writeFile(zw, "check-ins.md", b.String())
}

func (e *Exporter) writeMemories(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.memories == nil {
		return nil
	}

	facts, err := e.memories.ListApproved(ctx, user.ID)
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("# What Rumosol remembers\n\n")
	if len(facts) == 0 {
		b.WriteString("Nothing recorded yet.\n")
		return writeFile(zw, "memories.md", b.String())
	}

	for _, f := range facts {
		fmt.Fprintf(&b, "- **%s**", f.Content)
		if f.Category != "" {
			fmt.Fprintf(&b, " _(%s", f.Category)
			if f.Pinned {
				b.WriteString(", pinned")
			}
			b.WriteString(")_")
		}
		if !f.CreatedAt.IsZero() {
			fmt.Fprintf(&b, " — added %s", f.CreatedAt.Format("2 Jan 2006"))
		}
		b.WriteString("\n")
	}

	return writeFile(zw, "memories.md", b.String())
}

func (e *Exporter) writeDocuments(ctx context.Context, zw *zip.Writer, user users.User) error {
	docs, err := e.documents.List(ctx, user.ID)
	if err != nil {
		return err
	}

	used := make(map[string]int, len(docs))
	for _, doc := range docs {
		name := path.Join("documents", uniqueName(used, doc))

		if doc.SourceKind == documents.SourceNote {
			if err := writeFile(zw, name, doc.Body); err != nil {
				return err
			}
			continue
		}
		if e.storage == nil || doc.StorageKey == "" {
			continue
		}

		body, err := e.storage.Get(ctx, doc.StorageKey)
		if err != nil {
			// One unreadable blob must not cost the person the rest of their
			// export; the note in its place says what happened.
			if writeErr := writeFile(zw, name+".missing.txt",
				"Rumosol could not read this file back from storage.\n"); writeErr != nil {
				return writeErr
			}
			continue
		}

		entry, err := zw.Create(name)
		if err != nil {
			_ = body.Close()
			return apperr.Wrap(err, "start export entry")
		}
		_, copyErr := io.Copy(entry, body)
		_ = body.Close()
		if copyErr != nil {
			return apperr.Wrap(copyErr, "write export entry")
		}
	}
	return nil
}

func (e *Exporter) writeConversations(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.conversations == nil {
		return nil
	}

	convos, err := e.conversations.List(ctx, user.ID, conversationLimit)
	if err != nil {
		return err
	}

	used := make(map[string]int, len(convos))
	for _, c := range convos {
		messages, err := e.conversations.History(ctx, c.ID)
		if err != nil {
			return err
		}

		var b strings.Builder
		title := strings.TrimSpace(c.Title)
		if title == "" {
			title = "Untitled conversation"
		}
		fmt.Fprintf(&b, "# %s\n\n_%s_\n\n", title, c.CreatedAt.Format("2 January 2006"))

		for _, m := range messages {
			who := "Rumosol"
			if m.IsUser() {
				who = user.DisplayName
			}
			fmt.Fprintf(&b, "**%s** — %s\n\n%s\n\n",
				who, m.CreatedAt.Format("15:04"), strings.TrimSpace(m.Content))

			// The refs are what the coach was working from. Kept, because a
			// reply nobody can check is the thing this whole export exists to
			// argue against.
			if len(m.EvidenceRefs) > 0 {
				fmt.Fprintf(&b, "_Drew on: %s_\n\n", strings.Join(m.EvidenceRefs, ", "))
			}
		}

		name := slug(c.CreatedAt.Format("2006-01-02") + "-" + title)
		fmt.Fprintf(&b, "\n")
		if err := writeFile(zw, path.Join("conversations", nextName(used, name, ".md")), b.String()); err != nil {
			return err
		}
	}
	return nil
}

func writeFile(zw *zip.Writer, name, body string) error {
	entry, err := zw.Create(name)
	if err != nil {
		return apperr.Wrap(err, "start export entry %s", name)
	}
	if _, err := io.WriteString(entry, body); err != nil {
		return apperr.Wrap(err, "write export entry %s", name)
	}
	return nil
}

// uniqueName gives a document a filename a person would recognise, keeping the
// original extension for an upload.
func uniqueName(used map[string]int, doc documents.Document) string {
	ext := ".md"
	if doc.SourceKind == documents.SourceUpload {
		if e := path.Ext(doc.StorageKey); e != "" {
			ext = e
		}
	}
	return nextName(used, slug(doc.Title), ext)
}

// nextName disambiguates two documents that would otherwise collide.
//
// Two notes called "Physio notes" are entirely normal, and silently letting the
// second overwrite the first would lose data in an export whose entire purpose
// is not losing data.
func nextName(used map[string]int, base, ext string) string {
	if base == "" {
		base = "untitled"
	}
	used[base]++
	if n := used[base]; n > 1 {
		return fmt.Sprintf("%s-%d%s", base, n, ext)
	}
	return base + ext
}

func slug(s string) string {
	var b strings.Builder
	lastDash := true

	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// writeCrewMessages is what the person posted in crews. Only their own:
// what crewmates wrote is theirs to export, not this person's.
func (e *Exporter) writeCrewMessages(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.crewMessages == nil {
		return nil
	}
	msgs, err := e.crewMessages.AuthoredBy(ctx, user.ID)
	if err != nil {
		return err
	}
	body, err := json.MarshalIndent(msgs, "", "  ")
	if err != nil {
		return apperr.Wrap(err, "encode crew messages")
	}
	return writeFile(zw, "crews/messages.json", string(body)+"\n")
}

// writeFriends lists connections by name and handle, never by anybody else's
// email or anything they logged: those are theirs, not yours to export.
func (e *Exporter) writeFriends(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.friends == nil {
		return nil
	}
	o, err := e.friends.Overview(ctx, user.ID)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Friends\n\n")
	if o.Handle != "" {
		b.WriteString("Your handle: @" + o.Handle + "\n\n")
	}
	section := func(title string, people []friend.Person) {
		b.WriteString("## " + title + "\n\n")
		if len(people) == 0 {
			b.WriteString("(none)\n\n")
			return
		}
		for _, p := range people {
			line := "- " + p.DisplayName
			if p.Handle != "" {
				line += " (@" + p.Handle + ")"
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	people := func(cs []friend.Connection, status string) []friend.Person {
		var out []friend.Person
		for _, c := range cs {
			if status == "" || c.Status == status {
				out = append(out, c.Person)
			}
		}
		return out
	}
	section("Following", people(o.Following, friend.StatusAccepted))
	section("Requests you sent", people(o.Following, friend.StatusPending))
	section("Followers", people(o.Followers, ""))
	section("Requests waiting for you", people(o.Requests, ""))
	section("Blocked", o.Blocked)
	return writeFile(zw, "friends.md", b.String())
}

// writeMedications is each medication as it was described, stopped ones
// included, then every dose logged, newest day first. A stopped medication is
// part of the record: what someone took last year can matter to a doctor now.
func (e *Exporter) writeMedications(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.medications == nil {
		return nil
	}
	meds, doses, err := e.medications.History(ctx, user)
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("# Medications\n\n")
	if len(meds) == 0 {
		b.WriteString("Nothing recorded yet.\n")
		return writeFile(zw, "medications.md", b.String())
	}

	loc := user.Location()
	for _, m := range meds {
		fmt.Fprintf(&b, "## %s\n\n", m.Label())
		fmt.Fprintf(&b, "_%s · started %s", medication.Schedule(m), m.CreatedAt.In(loc).Format("2 Jan 2006"))
		if m.StoppedAt != nil {
			fmt.Fprintf(&b, " · stopped %s", m.StoppedAt.In(loc).Format("2 Jan 2006"))
		}
		b.WriteString("_\n\n")
		if notes := strings.TrimSpace(m.Notes); notes != "" {
			fmt.Fprintf(&b, "%s\n\n", notes)
		}
	}

	b.WriteString("## Doses\n\n")
	if len(doses) == 0 {
		b.WriteString("None logged.\n")
	}
	for _, d := range doses {
		slot := "unscheduled"
		if d.Slot != nil {
			slot = *d.Slot
		}
		fmt.Fprintf(&b, "- %s · %s · %s · %s (logged %s)\n",
			d.LogDate.Format("2006-01-02"), slot, d.Label(), d.Status, d.LoggedAt.In(loc).Format("15:04"))
	}

	return writeFile(zw, "medications.md", b.String())
}

// writeProgressChecks is every progress check, newest first, with each photo
// beside it under progress-photos/. A photo that will not read back is named
// in the list rather than failing the rest.
func (e *Exporter) writeProgressChecks(ctx context.Context, zw *zip.Writer, user users.User) error {
	if e.progress == nil {
		return nil
	}
	checks, err := e.progress.History(ctx, user)
	if err != nil {
		return err
	}

	scans, err := e.progress.Scans(ctx, user)
	if err != nil {
		return err
	}
	bodyFat, err := e.progress.BodyFat(ctx, user, checks)
	if err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("# Progress checks\n\n")
	if len(checks) == 0 && len(scans) == 0 {
		b.WriteString("Nothing recorded yet.\n")
		return writeFile(zw, "progress-checks.md", b.String())
	}
	if len(scans) > 0 {
		b.WriteString("## Body scans you entered\n\n")
		for _, s := range scans {
			fmt.Fprintf(&b, "- %s: %.1f%% body fat (%s)\n", s.ScannedOn.Format("2006-01-02"), s.BodyFatPct, s.Method)
		}
		b.WriteString("\n")
	}
	b.WriteString("Metric: kg and cm. \"carried\" marks a weight copied from the last known one.\n\n")

	cmp, _, ok, err := e.progress.SavedComparison(ctx, user)
	if err != nil {
		return err
	}
	if ok {
		fmt.Fprintf(&b, "## First and latest compared (%s to %s)\n\n", cmp.FromOn.Format("2006-01-02"), cmp.ToOn.Format("2006-01-02"))
		fmt.Fprintf(&b, "An observation from photos by %s, %s confidence, not a measurement.\n\n%s\n\n", cmp.Provider, cmp.Confidence, cmp.Summary)
		if cmp.Limits != "" {
			fmt.Fprintf(&b, "Limits: %s\n\n", cmp.Limits)
		}
	}

	for _, c := range checks {
		day := c.MeasuredOn.Format("2006-01-02")
		fmt.Fprintf(&b, "## %s\n\n", day)
		for _, m := range []struct {
			label string
			v     *float64
			unit  string
		}{
			{"Weight", c.WeightKg, "kg"},
			{"Waist", c.WaistCm, "cm"},
			{"Hips", c.HipsCm, "cm"},
			{"Chest", c.ChestCm, "cm"},
			{"Thigh", c.ThighCm, "cm"},
			{"Arm", c.ArmCm, "cm"},
			{"Neck", c.NeckCm, "cm"},
			{"Waist at its narrowest", c.WaistNarrowCm, "cm"},
			{"Height", c.HeightCm, "cm"},
		} {
			if m.v == nil {
				continue
			}
			fmt.Fprintf(&b, "- %s: %.1f %s", m.label, *m.v, m.unit)
			if m.unit == "kg" && c.WeightCarried {
				b.WriteString(" (carried)")
			}
			b.WriteString("\n")
		}
		if c.Profile != "" {
			fmt.Fprintf(&b, "- Tape equation: %s\n", c.Profile)
		}
		if c.Pose != "" {
			fmt.Fprintf(&b, "- Pose: %s\n", c.Pose)
		}
		if fat, ok := bodyFat[c.ID]; ok {
			fmt.Fprintf(&b, "- Estimated body fat: %.0f to %.0f%% (from %s, confidence %s). An estimate, not a measurement.\n",
				fat.Low, fat.High, fatSources[fat.Source], strings.ReplaceAll(string(fat.Confidence), "_", " "))
		}
		if p := c.PhotoEstimate; p != nil {
			fmt.Fprintf(&b, "- Read from %d photos by %s: %.1f to %.1f%%, quality %s\n", len(p.Poses), p.Provider, p.Low, p.High, p.Quality)
			for _, cue := range p.VisualCues {
				fmt.Fprintf(&b, "  - Seen: %s\n", cue)
			}
			for _, u := range p.UncertaintyFactors {
				fmt.Fprintf(&b, "  - Less certain because: %s\n", u)
			}
		}
		if c.Source == progresscheck.SourceAssisted {
			b.WriteString("- Began as a photo estimate you confirmed.\n")
		}
		for _, p := range c.Photos {
			mime, data, err := e.progress.PhotoBytes(ctx, user, p.MediaID)
			if err != nil {
				fmt.Fprintf(&b, "- Photo (%s): could not be read back from storage.\n", p.Pose)
				continue
			}
			name := fmt.Sprintf("progress-photos/%s-%s-%s%s", day, c.ID.String()[:8], p.Pose, photoExt(mime))
			if err := writeFile(zw, name, string(data)); err != nil {
				return err
			}
			fmt.Fprintf(&b, "- Photo (%s): %s\n", p.Pose, name)
		}
		b.WriteString("\n")
	}
	return writeFile(zw, "progress-checks.md", b.String())
}

// fatSources is what a body fat range rests on, in words.
var fatSources = map[bodycomp.Source]string{
	bodycomp.SourceTape:   "tape",
	bodycomp.SourcePhoto:  "photos",
	bodycomp.SourceHybrid: "tape and photos",
}

func photoExt(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".jpg"
	}
}
