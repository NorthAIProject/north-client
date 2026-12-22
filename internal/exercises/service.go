package exercises

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/workouts/plan"
)

// PageSize is how many exercises one browse page shows.
//
// Exported because the handler turns ?page= into an offset and the template
// renders the page links, so both need the same number; a second constant in
// either would page the list at one size and label it at another.
//
// 24 rather than the 60 this used to be: since migrations/20260827150000 every
// row carries a three-frame illustration, so a page is also 3x this many asset
// requests. It was already a truncating limit with no way past it — 60 of 186 —
// which is what paging is here to fix.
const PageSize = 24

// defaultLimit is PageSize under the name the non-browse callers use.
const defaultLimit = PageSize

// maxLimit caps what a caller can ask for, including the plan generator's
// candidate list.
const maxLimit = 200

// candidateLimit is how many catalog rows the plan generator may put in front
// of the model.
//
// A cap rather than the whole catalog: the candidate list is prompt tokens on
// every generation, and a list long enough to include everything is long
// enough that the model stops reading it.
const candidateLimit = 80

type Service struct {
	repo Repository
}

// Repository is the persistence Service needs. Service names it rather than
// the Postgres type so the database stays a detail of the composition root:
// NewRepository is what the process wires, and a test can hand Service
// anything that keeps the exercise catalog.
type Repository interface {
	Get(ctx context.Context, id uuid.UUID) (Exercise, error)
	GetBySlug(ctx context.Context, slug string) (Exercise, error)
	BySlugs(ctx context.Context, slugs []string) (map[string]Exercise, error)
	Search(ctx context.Context, f Filter) ([]Exercise, error)
	Count(ctx context.Context, f Filter) (int, error)
	ForEquipment(ctx context.Context, equipment []string, limit int) ([]Exercise, error)
	SlugForIllustration(ctx context.Context, illustration string) (string, error)
	SlugForVideo(ctx context.Context, videoURL string) (string, error)
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Exercise, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) GetBySlug(ctx context.Context, slug string) (Exercise, error) {
	return s.repo.GetBySlug(ctx, strings.TrimSpace(strings.ToLower(slug)))
}

// Search runs a browse query, returning the matches and the total count. The
// count is separate because the page shows "showing 60 of 143".
// Search returns one page of matching exercises and the total number that
// matched, which is what the browse page needs to draw its page links.
//
// The total counts every match, not the page — CountExercises deliberately
// carries no LIMIT or OFFSET.
func (s *Service) Search(ctx context.Context, f Filter) ([]Exercise, int, error) {
	f = normalize(f)

	found, err := s.repo.Search(ctx, f)
	if err != nil {
		return nil, 0, err
	}

	total, err := s.repo.Count(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	if total == 0 && f.Query != "" {
		return s.searchOtherNames(ctx, f)
	}

	return found, total, nil
}

// searchOtherNames answers a search the catalog's own names had nothing for
// from the names other apps and Portuguese and Spanish plans use, keeping the
// search's filters.
func (s *Service) searchOtherNames(ctx context.Context, f Filter) ([]Exercise, int, error) {
	slugs := slugsNamed(f.Query)
	if len(slugs) == 0 {
		return []Exercise{}, 0, nil
	}
	rows, err := s.repo.BySlugs(ctx, slugs)
	if err != nil {
		return nil, 0, err
	}
	found := make([]Exercise, 0, len(rows))
	for _, slug := range slugs {
		if e, ok := rows[slug]; ok && f.allows(e) {
			found = append(found, e)
		}
	}
	total := len(found)
	start := min(max(f.Offset, 0), total)
	return found[start:min(start+f.Limit, total)], total, nil
}

// allows applies the filters a name search leaves out, as SearchExercises does.
func (f Filter) allows(e Exercise) bool {
	return (f.Muscle == "" || slices.Contains(e.Primary, f.Muscle) || slices.Contains(e.Secondary, f.Muscle)) &&
		(f.Category == "" || e.Category == f.Category) &&
		(len(f.Equipment) == 0 || slices.Contains(f.Equipment, e.Equipment))
}

// SearchByName finds catalog exercises by name, optionally narrowed to
// equipment someone has.
//
// A narrower door than Search for callers outside this slice: the workouts
// swap panel needs "find me exercises called X that I can do", not the browse
// page's whole filter vocabulary. Keeping the Filter type out of the workouts
// Catalog interface is what lets that package depend on "somewhere to look
// exercises up" rather than on this one.
func (s *Service) SearchByName(ctx context.Context, query string, equipment []string, limit int) ([]Exercise, error) {
	found, _, err := s.Search(ctx, Filter{
		Query:     query,
		Equipment: equipment,
		Limit:     limit,
	})
	return found, err
}

// Candidates returns exercises someone with this equipment could perform, for
// the plan generator to choose from.
//
// Bodyweight is always included regardless of what they own: an exercise that
// needs nothing is available to everyone, and leaving it out would mean
// someone with only dumbbells is never offered a push-up.
func (s *Service) Candidates(ctx context.Context, equipment []string) ([]Exercise, error) {
	allowed := []string{EquipmentNone}
	for _, item := range equipment {
		item = strings.TrimSpace(strings.ToLower(item))
		if item == "" || item == EquipmentNone {
			continue
		}
		allowed = append(allowed, item)
	}

	return s.repo.ForEquipment(ctx, allowed, candidateLimit)
}

// Resolve looks up the given slugs, returning only those the catalog knows.
//
// Missing slugs are not an error: the model may name an exercise the catalog
// does not carry, and that plan is still valid — it just keeps the model's own
// muscle keys instead of the catalog's.
func (s *Service) Resolve(ctx context.Context, slugs []string) (map[string]Exercise, error) {
	wanted := make([]string, 0, len(slugs))
	seen := make(map[string]bool, len(slugs))

	for _, slug := range slugs {
		slug = strings.TrimSpace(strings.ToLower(slug))
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		wanted = append(wanted, slug)
	}

	return s.repo.BySlugs(ctx, wanted)
}

// normalize applies the defaults and drops filter values outside the
// vocabularies, so a hand-typed query string cannot ask for a muscle that
// cannot exist and get a confusingly empty page.
func normalize(f Filter) Filter {
	f.Query = strings.TrimSpace(f.Query)

	f.Muscle = strings.TrimSpace(strings.ToLower(f.Muscle))
	if f.Muscle != "" && !plan.IsMuscleGroup(f.Muscle) {
		f.Muscle = ""
	}

	f.Category = strings.TrimSpace(strings.ToLower(f.Category))
	if f.Category != "" && !isCategory(f.Category) {
		f.Category = ""
	}

	equipment := make([]string, 0, len(f.Equipment))
	for _, item := range f.Equipment {
		if item = strings.TrimSpace(strings.ToLower(item)); item != "" {
			equipment = append(equipment, item)
		}
	}
	f.Equipment = equipment

	if f.Limit <= 0 {
		f.Limit = defaultLimit
	}
	if f.Limit > maxLimit {
		f.Limit = maxLimit
	}

	// A negative offset is a malformed request, not a request for the end of
	// the list, and Postgres rejects it outright.
	if f.Offset < 0 {
		f.Offset = 0
	}

	return f
}

func isCategory(value string) bool {
	for _, category := range Categories {
		if category == value {
			return true
		}
	}
	return false
}

// IllustrationFor resolves a catalogue slug to the slug its artwork is filed
// under, and reports whether there is any.
//
// The two vocabularies disagree: North's catalogue came from FitMe and names
// the bench press barbell-bench-press-medium-grip, where the artwork upstream
// calls it bench-press. Only a column knows the mapping, so a caller that
// wants a picture cannot build the path from the slug it has.
//
// Exists for the messaging adapters, which send a URL rather than rendering a
// template and so cannot go through exerciseart.
func (s *Service) IllustrationFor(ctx context.Context, slug string) (string, bool) {
	e, err := s.GetBySlug(ctx, slug)
	if err != nil || !e.HasIllustration() {
		return "", false
	}
	return e.IllustrationSlug, true
}

// artworkLink matches Khepri's own address for a movement's pose frames, and
// captures the artwork directory.
var artworkLink = regexp.MustCompile(`/assets/exercises/([a-z0-9-]+)/(?:frame-\d\.svg|loop\.gif)`)

// videoLink matches a demonstration video address as the catalogue stores it.
var videoLink = regexp.MustCompile(`https://(?:www\.)?(?:youtu\.be/|youtube\.com/watch\?v=)[\w-]+`)

// SlugsLinkedIn finds the catalogue exercises a piece of text links to, in
// the order they first appear.
//
// For replies written by a provider that answers through its own agent, such
// as a Hermes gateway: it reads the catalogue however it reads it and passes
// the links on, so the links are the only trace of which exercise the reply is
// about. Artwork addresses are resolved through the illustration column,
// because the artwork and the catalogue name movements differently.
//
// A link that resolves to nothing is skipped; so is a lookup that fails. A
// reply missing its picture is better than a reply that fails.
func (s *Service) SlugsLinkedIn(ctx context.Context, text string) []string {
	var slugs []string
	add := func(slug string, err error) {
		if err == nil && slug != "" && !slices.Contains(slugs, slug) {
			slugs = append(slugs, slug)
		}
	}

	for _, m := range artworkLink.FindAllStringSubmatch(text, -1) {
		add(s.repo.SlugForIllustration(ctx, m[1]))
	}
	for _, url := range videoLink.FindAllString(text, -1) {
		add(s.repo.SlugForVideo(ctx, url))
	}
	return slugs
}
