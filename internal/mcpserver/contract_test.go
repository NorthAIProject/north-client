package mcpserver_test

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/agent"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/calculator"
	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/documents"
	"github.com/NorthAIProject/north-client/internal/exercises"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/habits"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/mcpserver"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/medications"
	"github.com/NorthAIProject/north-client/internal/preferences"
	"github.com/NorthAIProject/north-client/internal/sleep"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

var update = flag.Bool("update", false, "rewrite the tool contract golden file")

// toolContract is the part of a tool an outside agent depends on. Deliberately
// not the whole mcp.Tool: fields the SDK adds later should not fail this test,
// only changes to what Khepri actually promises.
type toolContract struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	ReadOnly    bool            `json:"readOnly"`
	Idempotent  bool            `json:"idempotent,omitempty"`
}

// A published tool surface is an interface other people build against — the
// north-connect skill, Hermes on the VPS, whatever a user has wired up. Renaming
// a tool or changing an argument breaks them silently, at their end, with no
// compile error anywhere in this repository.
//
// The package had no tests at all before this, and CI only compiled the binary.
func TestToolContractIsUnchanged(t *testing.T) {
	got := describeTools(t, "")

	encoded, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')

	golden := filepath.Join("testdata", "tools.golden.json")

	if *update {
		if err = os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(golden, encoded, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", golden)
		return
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v\n\nRun `go test ./internal/mcpserver/ -update` to create it.", err)
	}

	if string(encoded) != string(want) {
		t.Errorf("the published tool contract changed.\n\n"+
			"If the change is intended, run:\n"+
			"    go test ./internal/mcpserver/ -update\n"+
			"and review the diff — it is what every connected agent will see.\n\n"+
			"got:\n%s\nwant:\n%s", encoded, want)
	}
}

// A read-only token is shown only the tools it can call.
//
// Its own golden, rather than a derived assertion, because this is a published
// surface too: a client that asked for north:read plans from this list, and a
// tool appearing or vanishing from it is as visible a change as one appearing
// in the full contract.
func TestTheReadOnlyToolContractIsUnchanged(t *testing.T) {
	got := describeTools(t, mcpserver.ScopeRead)

	encoded, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')

	golden := filepath.Join("testdata", "tools.readonly.golden.json")

	if *update {
		if err = os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(golden, encoded, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", golden)
		return
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v\n\nRun `go test ./internal/mcpserver/ -update` to create it.", err)
	}

	if string(encoded) != string(want) {
		t.Errorf("the read-only tool contract changed.\n\n"+
			"If the change is intended, run:\n"+
			"    go test ./internal/mcpserver/ -update\n"+
			"and review the diff.\n\ngot:\n%s\nwant:\n%s", encoded, want)
	}
}

// The read-only surface must be exactly the read-only half of the full one.
//
// Derived rather than listed, so the two goldens cannot drift apart: if a new
// write tool is added and the read-only golden is regenerated carelessly, this
// fails.
func TestTheReadOnlySurfaceIsTheReadOnlyHalfOfTheFullOne(t *testing.T) {
	full := describeTools(t, "")
	readOnly := describeTools(t, mcpserver.ScopeRead)

	inReadOnly := make(map[string]bool, len(readOnly))
	for _, tool := range readOnly {
		inReadOnly[tool.Name] = true
		if !tool.ReadOnly {
			t.Errorf("%s is published to a read-only token but declares readOnly=false", tool.Name)
		}
	}

	for _, tool := range full {
		switch {
		case tool.ReadOnly && !inReadOnly[tool.Name]:
			t.Errorf("%s only reads but is hidden from a read-only token", tool.Name)
		case !tool.ReadOnly && inReadOnly[tool.Name]:
			t.Errorf("%s writes but is published to a read-only token", tool.Name)
		}
	}

	if len(readOnly) >= len(full) {
		t.Errorf("the read-only surface has %d tools and the full one %d; it must be smaller",
			len(readOnly), len(full))
	}
}

// An unrecognised scope gets the read-only surface, not the full one.
//
// A scope this build does not know is a scope it cannot honour, and the safe
// direction for an unknown is fewer tools. The empty scope is the deliberate
// exception, because it is what every token issued before scopes existed
// stores and those must keep working.
func TestAnUnknownScopeIsTreatedAsReadOnly(t *testing.T) {
	readOnly := len(describeTools(t, mcpserver.ScopeRead))

	for _, scope := range []string{"north:admin", "read", "nonsense", "north:read_write extra"} {
		if got := len(describeTools(t, scope)); got != readOnly {
			t.Errorf("scope %q published %d tools, want the %d a read-only token sees",
				scope, got, readOnly)
		}
	}

	// And the two that must be full access.
	full := len(describeTools(t, ""))
	if got := len(describeTools(t, mcpserver.ScopeReadWrite)); got != full {
		t.Errorf("north:read_write published %d tools, want the full %d", got, full)
	}
}

// The number of published tools, stated outright.
//
// The golden files would catch a change too, but a regenerated golden is a
// diff somebody can wave through. A count is a number in the test that has to
// be edited deliberately.
//
// It is what this test wires, not what production serves: Services here
// carries only Agent, so the tools that need Notifications — list_alerts and
// set_alert — do not register. See internal/agent/capabilities.go.
func TestTheToolCountIsWhatWeThinkItIs(t *testing.T) {
	const (
		wantFull     = 50
		wantReadOnly = 15
	)

	if got := len(describeTools(t, "")); got != wantFull {
		t.Errorf("the full surface publishes %d tools, want %d", got, wantFull)
	}
	if got := len(describeTools(t, mcpserver.ScopeRead)); got != wantReadOnly {
		t.Errorf("the read-only surface publishes %d tools, want %d", got, wantReadOnly)
	}
}

// Every tool must say whether it writes.
//
// The five read-only registry capabilities used to arrive with no annotations
// at all, which made them indistinguishable from calculate_macros — a tool that
// saves the plan it computes. A client honouring read-only mode had to either
// refuse all of them or write when it was told not to.
func TestEveryToolDeclaresWhetherItWrites(t *testing.T) {
	writers := map[string]bool{
		"add_goal_update":  true,
		"create_check_in":  true,
		"create_goal":      true,
		"ask_coach":        true,
		"calculate_macros": true,

		// Editing a training plan. Each inserts a new plan row, and the coach
		// holds every one of them behind an approval card for exactly that
		// reason — see internal/agent/workout_edits.go.
		"swap_workout_exercise":   true,
		"add_workout_exercise":    true,
		"remove_workout_exercise": true,
		// Generating a whole plan stores it as the one they follow.
		"create_workout_plan": true,
		// Changing a week, or which plan is followed.
		"set_training_week":       true,
		"move_training_session":   true,
		"set_active_workout_plan": true,
		// Changing the dose, order or start time of what is already there.
		"set_workout_prescription": true,
		"move_workout_exercise":    true,
		"set_workout_start_time":   true,

		// Meal plans: building one, changing one, eating from one, deleting one.
		"create_meal_plan": true,
		"edit_meal_plan":   true,
		"log_planned_meal": true,
		"delete_meal_plan": true,

		// Goals, habits and the weight to aim at.
		"update_goal":       true,
		"create_habit":      true,
		"update_habit":      true,
		"set_target_weight": true,

		// Medications. Each changes what someone is reminded to take.
		"add_medication":      true,
		"update_medication":   true,
		"stop_medication":     true,
		"log_medication_dose": true,

		// Taking back a log deletes it.
		"undo_log": true,

		// The day's logs. Each writes a row a person would otherwise have
		// typed into a form — see internal/agent/logging.go.
		"log_water":      true,
		"log_sleep":      true,
		"complete_habit": true,
		"record_weight":  true,
		"log_food":       true,
		// A photographed plate, as one entry.
		"log_meal_estimate": true,
		"log_activity":      true,
	}

	for _, tool := range describeTools(t, "") {
		if tool.ReadOnly == writers[tool.Name] {
			t.Errorf("%s reports readOnly=%t; it %s",
				tool.Name, tool.ReadOnly,
				map[bool]string{true: "writes", false: "only reads"}[writers[tool.Name]])
		}
	}
}

// The registry's schemas are hand-marshalled into MCP rather than inferred by
// the SDK, so nothing else checks that the conversion produced usable JSON.
func TestRegistrySchemasSurviveTheConversion(t *testing.T) {
	for _, tool := range describeTools(t, "") {
		if len(tool.InputSchema) == 0 {
			continue
		}
		var schema map[string]any
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Errorf("%s has an unparseable input schema: %v", tool.Name, err)
			continue
		}
		if schema["type"] != "object" {
			t.Errorf("%s declares a %v input schema; MCP arguments are always an object",
				tool.Name, schema["type"])
		}
	}
}

// describeTools registers every tool onto a server and reads back what a client
// would be shown.
func describeTools(t *testing.T, scope string) []toolContract {
	t.Helper()

	server := mcp.NewServer(&mcp.Implementation{Name: "north", Version: "test"}, nil)

	// Nil services: registration only declares tools, and no tool is invoked
	// here. A tool that touched a service at registration time would be doing
	// work at the wrong moment, and this would catch that too.
	mcpserver.Register(server, mcpserver.Services{Agent: testRegistry()}, users.User{ID: uuid.New()}, scope)

	client := mcp.NewClient(&mcp.Implementation{Name: "contract-test", Version: "test"}, nil)

	ctx := context.Background()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()

	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = serverSession.Close() }()

	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	out := make([]toolContract, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		c := toolContract{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: normalise(t, tool.InputSchema),
		}
		if tool.Annotations != nil {
			c.ReadOnly = tool.Annotations.ReadOnlyHint
			c.Idempotent = tool.Annotations.IdempotentHint
		}
		out = append(out, c)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// normalise re-marshals a schema so the golden file does not churn on
// whitespace or key ordering that carries no meaning.
func normalise(t *testing.T, raw any) json.RawMessage {
	t.Helper()
	if raw == nil {
		return nil
	}
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) == "null" {
		return nil
	}
	return out
}

// testRegistry builds the real capability list against services with no
// database behind them.
//
// agent.Build skips any service that is nil, so passing an empty Services would
// publish no tools and the contract would silently cover half the surface. The
// services are constructed with a nil pool instead: declaring a tool never
// touches the database, and this test never invokes one.
func testRegistry() *agent.Registry {
	return agent.Build(agent.Services{
		Exercises:   exercises.NewService(exercises.NewRepository(nil)),
		Calculator:  calculator.NewService(calculator.NewRepository(nil), nil),
		Goals:       goals.NewService(goals.NewRepository(nil)),
		Ingredients: meals.NewIngredientService(meals.NewRepository(nil)),
		FoodLog:     meals.NewFoodLogService(meals.NewRepository(nil)),
		CheckIns:    checkins.NewService(checkins.NewRepository(nil), nil),
		Documents:   documents.NewService(documents.NewRepository(nil), nil, nil),
		Workouts:    workouts.NewService(workouts.Options{Repository: workouts.NewRepository(nil)}),
		Users:       users.NewService(users.NewRepository(nil)),

		// The logging services, for the reason in the comment above: a nil one
		// is skipped by Build, so leaving these out would publish the five
		// logging tools nowhere and let their schemas drift unpinned.
		Hydration:  hydration.NewService(hydration.NewRepository(nil)),
		Sleep:      sleep.NewService(sleep.NewRepository(nil)),
		Habits:     habits.NewService(habits.NewRepository(nil)),
		Biometrics: biometrics.NewService(biometrics.NewRepository(nil)),
		Activity:   activity.NewService(activity.NewRepository(nil), nil),

		// Editing what exists rather than only creating it: meal plans, the
		// target weight and medications, so their schemas are pinned too.
		MealPlans:   meals.NewMealPlanService(meals.NewRepository(nil), calculator.NewService(calculator.NewRepository(nil), nil)),
		Preferences: preferences.NewService(preferences.NewRepository(nil)),
		Medications: medications.NewService(medications.NewRepository(nil)),
	})
}

// Quick capture must never become a tool.
//
// It parses free text into writes, so a capture tool would let the model hand
// a sentence to another model and write whatever came back — with the coach's
// approval card showing one opaque blob instead of the values. The whole reason
// internal/capture splits parse from commit is that a person reads the items in
// between; a tool would delete that person from the loop.
//
// The capabilities it shares with the coach are the individual writes —
// log_water, log_sleep, complete_habit, record_weight, log_food — each of which
// carries its own arguments onto its own card.
func TestCaptureIsNotPublishedAsATool(t *testing.T) {
	for _, tool := range describeTools(t, "") {
		if strings.HasPrefix(tool.Name, "capture") || strings.Contains(tool.Name, "quick_capture") {
			t.Errorf("%s publishes quick capture as a tool; see internal/capture's package doc", tool.Name)
		}
	}
}
