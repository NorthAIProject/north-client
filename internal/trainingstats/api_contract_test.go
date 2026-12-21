package trainingstats

import (
	"context"
	"testing"

	"github.com/NorthAIProject/north-client/internal/shared/apitest"
)

// The goldens are what every client decodes. Each block has two: one with
// enough history to read, one without.

func TestStrengthShape(t *testing.T) {
	st, err := service(regular()).Strength(context.Background(), user, "month")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_strength.golden.json", ProjectStrength(context.Background(), st))
}

func TestStrengthNeedsDataShape(t *testing.T) {
	st, err := service(beginner()).Strength(context.Background(), user, "month")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_strength_needs_data.golden.json", ProjectStrength(context.Background(), st))
}

func TestRepRecordsShape(t *testing.T) {
	table, err := service(regular()).RepRecords(context.Background(), user, "barbell-squat")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_rep_records.golden.json", ProjectRepRecords(table))
}

func TestBodyShape(t *testing.T) {
	b, err := service(regular()).Body(context.Background(), user, "month")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_body.golden.json", ProjectBody(context.Background(), b))
}

func TestBodyNeedsDataShape(t *testing.T) {
	b, err := service(beginner()).Body(context.Background(), user, "month")
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_body_needs_data.golden.json", ProjectBody(context.Background(), b))
}

func TestBalanceShape(t *testing.T) {
	b, err := service(follower()).Balance(context.Background(), user, 4)
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_balance.golden.json", ProjectBalance(context.Background(), b))
}

func TestBalanceNeedsDataShape(t *testing.T) {
	b, err := service(person{}).Balance(context.Background(), user, DefaultBalanceWeeks)
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_balance_needs_data.golden.json", ProjectBalance(context.Background(), b))
}

func TestPlanShape(t *testing.T) {
	p, err := service(follower()).Plan(context.Background(), user, 8)
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_plan.golden.json", ProjectPlan(context.Background(), p))
}

func TestPlanNoPlanShape(t *testing.T) {
	p, err := service(beginner()).Plan(context.Background(), user, DefaultPlanWeeks)
	if err != nil {
		t.Fatal(err)
	}
	apitest.AssertGolden(t, "trainingstats_plan_no_plan.golden.json", ProjectPlan(context.Background(), p))
}
