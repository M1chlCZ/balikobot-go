//nolint:testpackage // White-box tests inject the retry sleeper.
package balikobot

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func ptr[Value any](value Value) *Value {
	return &value
}

func branchResponseBody(t *testing.T, branches []Branch) []byte {
	t.Helper()
	entries := make([]map[string]any, 0, len(branches))
	for _, branch := range branches {
		entry := map[string]any{
			"id":      branch.ID,
			"type":    branch.Type,
			"name":    branch.Name,
			"street":  branch.Street,
			"city":    branch.City,
			"zip":     branch.Zip,
			"country": string(branch.Country),
		}
		if branch.Latitude != nil {
			entry["lat"] = *branch.Latitude
		}
		if branch.Longitude != nil {
			entry["lng"] = *branch.Longitude
		}
		entries = append(entries, entry)
	}
	body, err := json.Marshal(map[string]any{"status": 200, "branches": entries})
	if err != nil {
		t.Fatalf("marshal branches: %v", err)
	}
	return body
}

func countingBranchClient(t *testing.T, branches []Branch) (*Client, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	body := branchResponseBody(t, branches)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write(body)
	}))
	t.Cleanup(server.Close)
	return newTestClient(t, server), &requests
}

func branchClient(t *testing.T, branches []Branch) *Client {
	t.Helper()
	client, _ := countingBranchClient(t, branches)
	return client
}

func branchIDs(branches []Branch) []string {
	ids := make([]string, 0, len(branches))
	for _, branch := range branches {
		ids = append(ids, branch.ID)
	}
	return ids
}

func TestSearchBranchesFoldsCzechDiacritics(t *testing.T) {
	t.Parallel()

	client := branchClient(t, []Branch{
		{ID: "1", Name: "Praha Holešovice", City: "Praha", Zip: "17000"},
		{ID: "2", Name: "Plzeň sever", City: "Plzeň", Zip: "30100"},
		{ID: "3", Name: "Brno střed", City: "Brno", Zip: "60200"},
	})

	for query, want := range map[string][]string{
		"holesovice": {"1"},
		"Holešovice": {"1"},
		"PLZEŇ":      {"2"},
		"plzen":      {"2"},
		"PlZeN":      {"2"},
		"praha":      {"1"},
		"stred":      {"3"},
		"Střed":      {"3"},
	} {
		found, err := client.SearchBranches(t.Context(), "cp", "10", "CZ", query)
		if err != nil {
			t.Fatalf("SearchBranches(%q): %v", query, err)
		}
		if got := branchIDs(found); len(got) != len(want) || (len(want) > 0 && got[0] != want[0]) {
			t.Fatalf("SearchBranches(%q) = %v, want %v", query, got, want)
		}
	}
}

func TestSearchBranchesMatchesZip(t *testing.T) {
	t.Parallel()

	client := branchClient(t, []Branch{
		{ID: "1", Name: "Balíkovna A", Street: "Psí 1", City: "Praha", Zip: "11000"},
		{ID: "2", Name: "Balíkovna B", Street: "Psí 2", City: "Brno", Zip: "60200"},
	})

	found, err := client.SearchBranches(t.Context(), "cp", "10", "CZ", "60200")
	if err != nil || len(found) != 1 || found[0].ID != "2" {
		t.Fatalf("SearchBranches(zip) = %v, %v", branchIDs(found), err)
	}

	found, err = client.SearchBranches(t.Context(), "cp", "10", "CZ", "110")
	if err != nil || len(found) != 1 || found[0].ID != "1" {
		t.Fatalf("SearchBranches(partial zip) = %v, %v", branchIDs(found), err)
	}

	found, err = client.SearchBranches(t.Context(), "cp", "10", "CZ", "99999")
	if err != nil || len(found) != 0 {
		t.Fatalf("SearchBranches(unknown zip) = %v, %v", branchIDs(found), err)
	}
}

func TestSearchBranchesIgnoresStreetAndNameFallback(t *testing.T) {
	t.Parallel()

	client := branchClient(t, []Branch{
		{ID: "1", Name: "Balíkovna A", Street: "Holešovická 1", City: "Praha", Zip: "17000"},
		{ID: "2", Name: "11000", Street: "Psí 2", City: "Praha", Zip: "11000"},
	})

	found, err := client.SearchBranches(t.Context(), "cp", "10", "CZ", "holesovicka")
	if err != nil || len(found) != 0 {
		t.Fatalf("SearchBranches(street) = %v, %v; want no match", branchIDs(found), err)
	}

	found, err = client.SearchBranches(t.Context(), "cp", "10", "CZ", "11000")
	if err != nil || len(found) != 1 || found[0].ID != "2" {
		t.Fatalf("SearchBranches(zip name fallback) = %v, %v", branchIDs(found), err)
	}
}

func TestSearchBranchesRejectsInvalidArguments(t *testing.T) {
	t.Parallel()

	client, requests := countingBranchClient(t, []Branch{{ID: "1", Name: "Praha", Zip: "11000"}})
	for name, call := range map[string]func() error{
		"blank query": func() error {
			_, err := client.SearchBranches(t.Context(), "cp", "10", "CZ", "   ")
			return err
		},
		"invalid carrier": func() error {
			_, err := client.SearchBranches(t.Context(), "!!", "10", "CZ", "praha")
			return err
		},
		"invalid country": func() error {
			_, err := client.SearchBranches(t.Context(), "cp", "10", "CZECH", "praha")
			return err
		},
		"invalid service": func() error {
			_, err := client.SearchBranches(t.Context(), "cp", "", "CZ", "praha")
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("%s = %v, want ErrInvalidRequest", name, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("requests = %d, want 0", requests.Load())
	}
}

func TestNearestBranchesSkipsInvalidCoordinates(t *testing.T) {
	t.Parallel()

	client := branchClient(t, []Branch{
		{ID: "near", Name: "Near", Latitude: ptr(50.08), Longitude: ptr(14.42)},
		{ID: "far", Name: "Far", Latitude: ptr(49.19), Longitude: ptr(16.60)},
		{ID: "none", Name: "None", Zip: "11000"},
		{ID: "latitudeonly", Name: "Latitude only", Latitude: ptr(50.08)},
		{ID: "outofrange", Name: "Out of range", Latitude: ptr(200.0), Longitude: ptr(14.42)},
		{ID: "nullisland", Name: "Null island", Latitude: ptr(0.0), Longitude: ptr(0.0)},
	})

	found, err := client.NearestBranches(t.Context(), "cp", "10", "CZ", 50.07, 14.43, 2)
	if err != nil {
		t.Fatalf("NearestBranches: %v", err)
	}
	if got := branchIDs(found); len(got) != 2 || got[0] != "near" || got[1] != "far" {
		t.Fatalf("NearestBranches = %v, want [near far]", got)
	}
	for _, branch := range found {
		if branch.Latitude == nil || branch.Longitude == nil {
			t.Fatalf("branch without coordinates = %#v", branch)
		}
		if math.IsNaN(*branch.Latitude) || math.IsNaN(*branch.Longitude) {
			t.Fatalf("NaN coordinate = %#v", branch)
		}
	}
}

func TestNearestBranchesAppliesLimit(t *testing.T) {
	t.Parallel()

	client := branchClient(t, []Branch{
		{ID: "near", Name: "Near", Latitude: ptr(50.08), Longitude: ptr(14.42)},
		{ID: "middle", Name: "Middle", Latitude: ptr(49.19), Longitude: ptr(16.60)},
		{ID: "far", Name: "Far", Latitude: ptr(49.84), Longitude: ptr(18.29)},
	})

	for name, testCase := range map[string]struct {
		limit int
		want  []string
	}{
		"limit one":       {limit: 1, want: []string{"near"}},
		"limit two":       {limit: 2, want: []string{"near", "middle"}},
		"zero is all":     {limit: 0, want: []string{"near", "middle", "far"}},
		"negative is all": {limit: -3, want: []string{"near", "middle", "far"}},
		"over length":     {limit: 10, want: []string{"near", "middle", "far"}},
	} {
		found, err := client.NearestBranches(t.Context(), "cp", "10", "CZ", 50.07, 14.43, testCase.limit)
		if err != nil {
			t.Fatalf("NearestBranches(%s): %v", name, err)
		}
		got := branchIDs(found)
		if len(got) != len(testCase.want) {
			t.Fatalf("NearestBranches(%s) = %v, want %v", name, got, testCase.want)
		}
		for index := range testCase.want {
			if got[index] != testCase.want[index] {
				t.Fatalf("NearestBranches(%s) = %v, want %v", name, got, testCase.want)
			}
		}
	}
}

func TestNearestBranchesBreaksTiesByID(t *testing.T) {
	t.Parallel()

	client := branchClient(t, []Branch{
		{ID: "c", Name: "C", Latitude: ptr(50.0), Longitude: ptr(14.0)},
		{ID: "a", Name: "A", Latitude: ptr(50.0), Longitude: ptr(14.0)},
		{ID: "b", Name: "B", Latitude: ptr(50.0), Longitude: ptr(14.0)},
	})

	found, err := client.NearestBranches(t.Context(), "cp", "10", "CZ", 50.07, 14.43, 0)
	if err != nil {
		t.Fatalf("NearestBranches: %v", err)
	}
	got := branchIDs(found)
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("NearestBranches tie order = %v, want [a b c]", got)
	}
}

func TestNearestBranchesRejectsInvalidReferencePoint(t *testing.T) {
	t.Parallel()

	client, requests := countingBranchClient(t, []Branch{
		{ID: "1", Name: "Praha", Zip: "11000", Latitude: ptr(50.08), Longitude: ptr(14.42)},
	})
	for name, point := range map[string][2]float64{
		"nan latitude":      {math.NaN(), 14.43},
		"nan longitude":     {50.07, math.NaN()},
		"infinite latitude": {math.Inf(1), 14.43},
		"latitude too high": {91, 14.43},
		"longitude too low": {50.07, -181},
	} {
		_, err := client.NearestBranches(t.Context(), "cp", "10", "CZ", point[0], point[1], 0)
		if !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("%s = %v, want ErrInvalidRequest", name, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("requests = %d, want 0", requests.Load())
	}
}

func TestBranchDiscoveryRetriesReadOnlyCalls(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	body := branchResponseBody(t, []Branch{
		{ID: "1", Name: "Praha Holešovice", City: "Praha", Zip: "17000", Latitude: ptr(50.08), Longitude: ptr(14.42)},
	})
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1)%2 == 1 {
			response.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write(body)
	}))
	t.Cleanup(server.Close)
	client := newTestClientWithConfig(t, server, func(config *Config) {
		config.RetryPolicy = RetryPolicy{MaxAttempts: 3, BaseBackoff: 10 * time.Millisecond}
	})
	var delays []time.Duration
	client.sleep = recordingSleep(&delays)

	found, err := client.SearchBranches(t.Context(), "cp", "10", "CZ", "holesovice")
	if err != nil || len(found) != 1 || attempts.Load() != 2 || len(delays) != 1 {
		t.Fatalf("SearchBranches = %v, %v; attempts = %d, delays = %v",
			branchIDs(found), err, attempts.Load(), delays)
	}

	attempts.Store(0)
	delays = nil
	found, err = client.NearestBranches(t.Context(), "cp", "10", "CZ", 50.07, 14.43, 0)
	if err != nil || len(found) != 1 || attempts.Load() != 2 || len(delays) != 1 {
		t.Fatalf("NearestBranches = %v, %v; attempts = %d, delays = %v",
			branchIDs(found), err, attempts.Load(), delays)
	}
}
