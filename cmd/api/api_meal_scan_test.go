package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/NorthAIProject/north-client/internal/config"
)

// A scanned plate, with grams the person corrected, raises the day by its
// calories once however often Add is sent, and deleting it takes them back.
func TestMealEstimateAPI(t *testing.T) {
	api := newAPIClient(t)

	type foodLog struct {
		Entries []struct {
			ID, Label string
			Macros    struct{ Calories float64 }
		}
		Totals struct{ Calories float64 }
	}
	day := func(status int, method, path, body string) foodLog {
		t.Helper()
		rec := api.call(method, path, body)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		var log foodLog
		if err := json.Unmarshal(rec.Body.Bytes(), &log); err != nil {
			t.Fatal(err)
		}
		return log
	}

	const id = "7a0a7a3e-0c0b-4b3c-9f43-0d5f6f6f0001"
	// The calories sent back are wrong on purpose: the server works out its own.
	const plate = `{"id":"` + id + `","name":"Salmon bowl","items":[
		{"name":"Salmon","grams":100,"calories":9999,"proteinG":20,"carbG":0,"fatG":10},
		{"name":"Rice","grams":150,"calories":0,"proteinG":4,"carbG":42,"fatG":0}]}`
	const kcal = 24*4 + 42*4 + 10*9

	for range 2 {
		log := day(http.StatusCreated, http.MethodPost, "/api/v1/nutrition/log/estimates", plate)
		if len(log.Entries) != 1 || log.Entries[0].Label != "Salmon bowl" || log.Totals.Calories != kcal {
			t.Fatalf("log = %+v, want one salmon bowl at %d kcal", log, kcal)
		}
	}
	if log := day(http.StatusOK, http.MethodDelete, "/api/v1/nutrition/log/"+id, ""); len(log.Entries) != 0 || log.Totals.Calories != 0 {
		t.Errorf("after deleting: %+v", log)
	}

	if rec := api.call(http.MethodPost, "/api/v1/nutrition/log/estimates", `{"id":"`+id+`","name":"Nothing","items":[]}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a plate with nothing on it: %d, want 422", rec.Code)
	}
}

// With no provider that may see the photo, a scan says so. It never falls back
// to the free chain, and the hourly limit still counts it.
func TestMealScanAPIWithoutAProvider(t *testing.T) {
	handler, pool := testRoutesAndPool(t, func(cfg *config.Config) { cfg.Quota.MealScans = 1 })
	bearer := "Bearer " + signIn(t, pool).Value

	for i, want := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, multipartRequest(t, "/api/v1/nutrition/scans", "photo", "plate.jpg", "image/jpeg", []byte("\xFF\xD8\xFF\xE0 plate"), bearer))
		if rec.Code != want {
			t.Errorf("scan %d: %d %s, want %d", i+1, rec.Code, rec.Body, want)
		}
	}
}
