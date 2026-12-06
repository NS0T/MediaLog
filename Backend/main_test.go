package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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

type fakeBackupImportTx struct {
	results     []bool
	insertErrAt int
	inserts     int
	committed   bool
	rolledBack  bool
}

func (tx *fakeBackupImportTx) InsertBackupItem(_ context.Context, _ BackupItem) (bool, error) {
	tx.inserts++
	if tx.insertErrAt == tx.inserts {
		return false, errors.New("insert failed")
	}
	return tx.results[tx.inserts-1], nil
}
func (tx *fakeBackupImportTx) Commit() error   { tx.committed = true; return nil }
func (tx *fakeBackupImportTx) Rollback() error { tx.rolledBack = true; return nil }

type fakeBackupImporter struct {
	tx  *fakeBackupImportTx
	err error
}

func (s fakeBackupImporter) BeginBackupImport(context.Context) (backupImportTx, error) {
	return s.tx, s.err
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

func TestImportBackupHandlerSuccessAndDuplicates(t *testing.T) {
	tx := &fakeBackupImportTx{results: []bool{true, false}}
	handler := importBackupHandler(fakeBackupImporter{tx: tx})
	body := `[{"id":1,"title":"Hades","mediaType":"game","rating":4.5,"source":"igdb","externalId":"1","status":"playing","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"},{"title":"Hades","mediaType":"game","source":"igdb","externalId":"1","status":"planned"}]`
	request := httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !tx.committed || tx.rolledBack {
		t.Fatalf("status=%d committed=%t rollback=%t", response.Code, tx.committed, tx.rolledBack)
	}
	var summary ImportSummary
	if err := json.NewDecoder(response.Body).Decode(&summary); err != nil {
		t.Fatal(err)
	}
	if summary.Imported != 1 || summary.Skipped != 1 {
		t.Fatalf("unexpected summary: %#v", summary)
	}
}

func TestImportBackupHandlerRejectsInvalidFileAndRollsBackFailure(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		response := httptest.NewRecorder()
		importBackupHandler(fakeBackupImporter{}).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader(`[{"title":"Bad","mediaType":"game","source":"igdb","status":"playing"}]`)))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", response.Code)
		}
	})
	t.Run("transaction failure", func(t *testing.T) {
		tx := &fakeBackupImportTx{results: []bool{true, true}, insertErrAt: 2}
		body := `[{"title":"A","mediaType":"game","source":"manual","status":"planned"},{"title":"B","mediaType":"game","source":"manual","status":"planned"}]`
		response := httptest.NewRecorder()
		importBackupHandler(fakeBackupImporter{tx: tx}).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader(body)))
		if response.Code != http.StatusInternalServerError || !tx.rolledBack || tx.committed {
			t.Fatalf("status=%d rollback=%t committed=%t", response.Code, tx.rolledBack, tx.committed)
		}
	})
}

func TestDiscoverHandlerRejectsInvalidType(t *testing.T) {
	response := httptest.NewRecorder()
	handler := discoverHandlerWithProviders(nil, discoverProviders{}, newDiscoverCache(time.Minute, 1))
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/discover?type=books", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestImportHandlerUsesGenericFailureAndMethodValidation(t *testing.T) {
	t.Run("method", func(t *testing.T) {
		response := httptest.NewRecorder()
		importBackupHandler(fakeBackupImporter{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/import", nil))
		if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "POST" {
			t.Fatalf("unexpected method response: %d %q", response.Code, response.Header().Get("Allow"))
		}
	})
	t.Run("database error", func(t *testing.T) {
		response := httptest.NewRecorder()
		body := `[{"title":"A","mediaType":"game","source":"manual","status":"planned"}]`
		importBackupHandler(fakeBackupImporter{err: errors.New("database connection details")}).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/import", strings.NewReader(body)))
		if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "connection details") {
			t.Fatalf("unexpected error response: %q", response.Body.String())
		}
	})
}

func TestInitialMigrationIsNonDestructiveAndRecorded(t *testing.T) {
	contents, err := os.ReadFile("../db/migrations/001_initial_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(contents)
	for _, required := range []string{"CREATE TABLE IF NOT EXISTS schema_migrations", "CREATE TABLE IF NOT EXISTS items", "CREATE INDEX IF NOT EXISTS", "INSERT INTO schema_migrations", "ON CONFLICT (version) DO NOTHING"} {
		if !strings.Contains(sql, required) {
			t.Errorf("migration is missing %q", required)
		}
	}
	for _, forbidden := range []string{"DROP TABLE", "TRUNCATE", "DELETE FROM"} {
		if strings.Contains(sql, forbidden) {
			t.Errorf("migration contains destructive statement %q", forbidden)
		}
	}
}

func TestLocalServerSecurityDefaults(t *testing.T) {
	server := newLocalServer(http.NewServeMux())
	if server.Addr != "127.0.0.1:8080" {
		t.Fatalf("addr = %q", server.Addr)
	}
	if server.ReadHeaderTimeout <= 0 || server.ReadTimeout <= 0 || server.WriteTimeout <= 0 || server.IdleTimeout <= 0 {
		t.Fatalf("server timeouts are not configured: %#v", server)
	}
}
