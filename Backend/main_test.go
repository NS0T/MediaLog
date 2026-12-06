package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeItemUpdateStore struct {
	mediaType   string
	itemTypeErr error
	updateErr   error
	updated     Item
	updateCalls int
	input       UpdateItemRequest
}

func (s *fakeItemUpdateStore) ItemType(context.Context, int64) (string, error) {
	return s.mediaType, s.itemTypeErr
}

func (s *fakeItemUpdateStore) UpdateItem(
	_ context.Context,
	_ int64,
	input UpdateItemRequest,
) (Item, error) {
	s.updateCalls++
	s.input = input
	return s.updated, s.updateErr
}

func testProvider(calls *int, item DiscoverItem, errMessage string) discoverProvider {
	return func(context.Context, *sql.DB, string) ([]DiscoverItem, string) {
		*calls = *calls + 1
		if errMessage != "" {
			return nil, errMessage
		}
		return []DiscoverItem{item}, ""
	}
}

func testProviders(
	animeCalls *int,
	movieCalls *int,
	seriesCalls *int,
	gameCalls *int,
	animeError string,
) discoverProviders {
	return discoverProviders{
		Anime:  testProvider(animeCalls, DiscoverItem{Title: "Anime", Source: "anilist", ExternalID: "1"}, animeError),
		Movies: testProvider(movieCalls, DiscoverItem{Title: "Movie", Source: "tmdb", ExternalID: "movie:1"}, ""),
		Series: testProvider(seriesCalls, DiscoverItem{Title: "Series", Source: "tmdb", ExternalID: "series:1"}, ""),
		Games:  testProvider(gameCalls, DiscoverItem{Title: "Game", Source: "igdb", ExternalID: "1"}, ""),
	}
}

func discoverResponse(t *testing.T, handler http.Handler, target string) map[string]DiscoverSection {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var body map[string]DiscoverSection
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body
}

func TestNormalizeDiscoverType(t *testing.T) {
	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{"", "All", true},
		{"all", "All", true},
		{"Games", "Games", true},
		{" anime ", "Anime", true},
		{"MOVIES", "Movies", true},
		{"Series", "Series", true},
		{"Music", "", false},
	}

	for _, test := range tests {
		got, ok := normalizeDiscoverType(test.input)
		if got != test.want || ok != test.ok {
			t.Errorf("normalizeDiscoverType(%q) = (%q, %t), want (%q, %t)", test.input, got, ok, test.want, test.ok)
		}
	}
}

func TestDiscoverHandlerSelectsOnlyRequestedProvider(t *testing.T) {
	var animeCalls, movieCalls, seriesCalls, gameCalls int
	handler := discoverHandlerWithProviders(
		nil,
		testProviders(&animeCalls, &movieCalls, &seriesCalls, &gameCalls, ""),
		newDiscoverCache(time.Minute, 10),
	)

	body := discoverResponse(t, handler, "/api/discover?type=Games&q=hades")
	if len(body) != 1 || len(body["Games"].Items) != 1 {
		t.Fatalf("unexpected Games response: %#v", body)
	}
	game := body["Games"].Items[0]
	if game.Title != "Game" || game.Source != "igdb" || game.ExternalID != "1" {
		t.Fatalf("Games result does not match the frontend shape: %#v", game)
	}
	if animeCalls != 0 || movieCalls != 0 || seriesCalls != 0 || gameCalls != 1 {
		t.Fatalf("provider calls = anime:%d movies:%d series:%d games:%d", animeCalls, movieCalls, seriesCalls, gameCalls)
	}
}

func TestDiscoverHandlerAllIsolatesProviderErrors(t *testing.T) {
	var animeCalls, movieCalls, seriesCalls, gameCalls int
	handler := discoverHandlerWithProviders(
		nil,
		testProviders(&animeCalls, &movieCalls, &seriesCalls, &gameCalls, "AniList unavailable"),
		newDiscoverCache(time.Minute, 10),
	)

	body := discoverResponse(t, handler, "/api/discover?type=All&q=test")
	if body["Anime"].Error != "AniList unavailable" {
		t.Fatalf("Anime error = %q", body["Anime"].Error)
	}
	for _, section := range []string{"Movies", "Series", "Games"} {
		if body[section].Error != "" || len(body[section].Items) != 1 {
			t.Fatalf("%s was not returned independently: %#v", section, body[section])
		}
	}
	if animeCalls != 1 || movieCalls != 1 || seriesCalls != 1 || gameCalls != 1 {
		t.Fatalf("provider calls = anime:%d movies:%d series:%d games:%d", animeCalls, movieCalls, seriesCalls, gameCalls)
	}

	discoverResponse(t, handler, "/api/discover?type=All&q=test")
	if animeCalls != 2 || movieCalls != 2 || seriesCalls != 2 || gameCalls != 2 {
		t.Fatal("an error response was cached")
	}
}

func TestDiscoverHandlerCachesByTypeAndSearch(t *testing.T) {
	var animeCalls, movieCalls, seriesCalls, gameCalls int
	handler := discoverHandlerWithProviders(
		nil,
		testProviders(&animeCalls, &movieCalls, &seriesCalls, &gameCalls, ""),
		newDiscoverCache(time.Minute, 10),
	)

	discoverResponse(t, handler, "/api/discover?type=Games&q=hades")
	discoverResponse(t, handler, "/api/discover?type=Games&q=hades")
	if gameCalls != 1 {
		t.Fatalf("repeated Games query called provider %d times, want 1", gameCalls)
	}

	discoverResponse(t, handler, "/api/discover?type=Games&q=celeste")
	if gameCalls != 2 {
		t.Fatalf("different search called Games provider %d times, want 2", gameCalls)
	}

	discoverResponse(t, handler, "/api/discover?type=All&q=hades")
	if animeCalls != 1 || movieCalls != 1 || seriesCalls != 1 || gameCalls != 3 {
		t.Fatalf("All query did not use separate cache key: anime:%d movies:%d series:%d games:%d", animeCalls, movieCalls, seriesCalls, gameCalls)
	}
	discoverResponse(t, handler, "/api/discover?type=All&q=hades")
	if animeCalls != 1 || movieCalls != 1 || seriesCalls != 1 || gameCalls != 3 {
		t.Fatal("repeated All query was not cached")
	}
}

func TestDiscoverCacheExpiresAndRespectsSizeLimit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cache := newDiscoverCache(time.Minute, 1)
	cache.now = func() time.Time { return now }
	sections := map[string]DiscoverSection{"Games": {Items: []DiscoverItem{{Title: "Game"}}}}
	cache.put("first", sections)
	now = now.Add(time.Second)
	cache.put("second", sections)
	if _, ok := cache.get("first"); ok {
		t.Fatal("cache exceeded its size limit")
	}
	now = now.Add(time.Minute)
	if _, ok := cache.get("second"); ok {
		t.Fatal("expired cache entry was returned")
	}
}

func TestUpdateItemHandlerSuccess(t *testing.T) {
	rating := 4.5
	store := &fakeItemUpdateStore{
		mediaType: "game",
		updated: Item{
			ID: 1, Title: "Hades", Type: "Games", Rating: &rating,
			Status: "playing", Notes: "One more run",
		},
	}

	req := httptest.NewRequest(
		http.MethodPut,
		"/api/items/1",
		strings.NewReader(`{"rating":4.5,"status":"playing","notes":"  One more run  "}`),
	)
	response := httptest.NewRecorder()
	updateItemHandler(store).ServeHTTP(response, req)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if store.updateCalls != 1 || store.input.Status != "playing" || store.input.Notes != "One more run" {
		t.Fatalf("unexpected update input: %#v", store.input)
	}

	var item Item
	if err := json.NewDecoder(response.Body).Decode(&item); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if item.ID != 1 || item.Status != "playing" || item.Rating == nil || *item.Rating != 4.5 {
		t.Fatalf("unexpected updated item: %#v", item)
	}
}

func TestUpdateItemHandlerRejectsInvalidRatingAndStatus(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"rating", `{"rating":5.5,"status":"playing"}`},
		{"game status", `{"rating":4,"status":"watching"}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &fakeItemUpdateStore{mediaType: "game"}
			req := httptest.NewRequest(http.MethodPut, "/api/items/1", strings.NewReader(test.body))
			response := httptest.NewRecorder()
			updateItemHandler(store).ServeHTTP(response, req)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
			if store.updateCalls != 0 {
				t.Fatal("invalid update reached the store")
			}
		})
	}
}

func TestUpdateItemHandlerRejectsInvalidIDAndMissingItem(t *testing.T) {
	t.Run("invalid id", func(t *testing.T) {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/items/nope", strings.NewReader(`{"rating":4,"status":"playing"}`))
		updateItemHandler(&fakeItemUpdateStore{mediaType: "game"}).ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
		}
	})

	t.Run("missing item", func(t *testing.T) {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/items/99", strings.NewReader(`{"rating":4,"status":"playing"}`))
		updateItemHandler(&fakeItemUpdateStore{itemTypeErr: errItemNotFound}).ServeHTTP(response, req)
		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
		}
	})
}

func TestCalculateStatsAndEmptyLibrary(t *testing.T) {
	rating := 4.0
	stats := calculateStats([]statsRow{{MediaType: "game", Status: "playing", Rating: &rating}, {MediaType: "anime", Status: "completed"}, {MediaType: "movie", Status: "planned"}, {MediaType: "series", Status: "dropped"}})
	if stats.Games != 1 || stats.Anime != 1 || stats.Movies != 1 || stats.Series != 1 || stats.InProgress != 1 || stats.Completed != 1 || stats.Planned != 1 || stats.Dropped != 1 || stats.AverageRating == nil || *stats.AverageRating != 4 {
		t.Fatalf("unexpected stats: %#v", stats)
	}
	empty := calculateStats(nil)
	if empty.Games != 0 || empty.AverageRating != nil {
		t.Fatalf("unexpected empty stats: %#v", empty)
	}
}

func TestBackupWritersHeadersAndEmptyLibrary(t *testing.T) {
	jsonResponse := httptest.NewRecorder()
	if err := writeJSONBackup(jsonResponse, []BackupItem{}); err != nil {
		t.Fatal(err)
	}
	if jsonResponse.Header().Get("Content-Type") != "application/json; charset=utf-8" || jsonResponse.Header().Get("Content-Disposition") == "" || strings.TrimSpace(jsonResponse.Body.String()) != "[]" {
		t.Fatalf("unexpected JSON export: headers=%v body=%q", jsonResponse.Header(), jsonResponse.Body.String())
	}
	csvResponse := httptest.NewRecorder()
	if err := writeCSVBackup(csvResponse, []BackupItem{}); err != nil {
		t.Fatal(err)
	}
	if csvResponse.Header().Get("Content-Type") != "text/csv; charset=utf-8" || !strings.HasPrefix(csvResponse.Body.String(), "id,title,media_type") {
		t.Fatalf("unexpected CSV export: headers=%v body=%q", csvResponse.Header(), csvResponse.Body.String())
	}
}
