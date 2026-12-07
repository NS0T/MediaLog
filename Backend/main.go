package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

type Item struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Type      string    `json:"type"`
	Rating    *float64  `json:"rating"`
	Cover     string    `json:"cover"`
	Status    string    `json:"status"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"createdAt"`
}

type LibraryStats struct {
	Games         int      `json:"games"`
	Anime         int      `json:"anime"`
	Movies        int      `json:"movies"`
	Series        int      `json:"series"`
	Completed     int      `json:"completed"`
	Planned       int      `json:"planned"`
	InProgress    int      `json:"inProgress"`
	Dropped       int      `json:"dropped"`
	AverageRating *float64 `json:"averageRating"`
}

type statsRow struct {
	MediaType, Status string
	Rating            *float64
}

type BackupItem struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	MediaType   string    `json:"mediaType"`
	Rating      *float64  `json:"rating"`
	CoverURL    *string   `json:"coverUrl"`
	Source      string    `json:"source"`
	ExternalID  *string   `json:"externalId"`
	ReleaseYear *int16    `json:"releaseYear"`
	Status      string    `json:"status"`
	Notes       *string   `json:"notes"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type ImportSummary struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
}

type backupImportTx interface {
	InsertBackupItem(context.Context, BackupItem) (bool, error)
	Commit() error
	Rollback() error
}

type backupImporter interface {
	BeginBackupImport(context.Context) (backupImportTx, error)
}

type postgresBackupImporter struct{ db *sql.DB }
type postgresBackupImportTx struct{ tx *sql.Tx }

type CreateItemRequest struct {
	Title      string   `json:"title"`
	Type       string   `json:"type"`
	Rating     *float64 `json:"rating"`
	CoverURL   string   `json:"coverUrl"`
	Source     string   `json:"source"`
	ExternalID string   `json:"externalId"`
	Status     string   `json:"status"`
	Notes      string   `json:"notes"`
}

type UpdateItemRequest struct {
	Rating *float64 `json:"rating"`
	Status string   `json:"status"`
	Notes  string   `json:"notes"`
}

type itemUpdateStore interface {
	ItemType(context.Context, int64) (string, error)
	UpdateItem(context.Context, int64, UpdateItemRequest) (Item, error)
}

type postgresItemUpdateStore struct {
	db *sql.DB
}

var errItemNotFound = errors.New("item not found")

type DiscoverItem struct {
	Title      string `json:"title"`
	Cover      string `json:"cover"`
	Year       string `json:"year"`
	Added      bool   `json:"added"`
	Source     string `json:"source"`
	ExternalID string `json:"externalId"`
}

type DiscoverSection struct {
	Items []DiscoverItem `json:"items"`
	Error string         `json:"error,omitempty"`
}

type discoverProvider func(context.Context, *sql.DB, string) ([]DiscoverItem, string)

type discoverProviders struct {
	Anime  discoverProvider
	Movies discoverProvider
	Series discoverProvider
	Games  discoverProvider
}

type discoverCacheEntry struct {
	Sections  map[string]DiscoverSection
	CreatedAt time.Time
}

type discoverCache struct {
	mu         sync.Mutex
	entries    map[string]discoverCacheEntry
	ttl        time.Duration
	maxEntries int
	now        func() time.Time
}

type aniListResponse struct {
	Data struct {
		Page struct {
			Media []struct {
				ID    int64 `json:"id"`
				Title struct {
					English string `json:"english"`
					Romaji  string `json:"romaji"`
				} `json:"title"`
				CoverImage struct {
					Large string `json:"large"`
				} `json:"coverImage"`
				StartDate struct {
					Year *int `json:"year"`
				} `json:"startDate"`
			} `json:"media"`
		} `json:"Page"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type tmdbResponse struct {
	Results []struct {
		ID           int64  `json:"id"`
		Title        string `json:"title"`
		Name         string `json:"name"`
		PosterPath   string `json:"poster_path"`
		ReleaseDate  string `json:"release_date"`
		FirstAirDate string `json:"first_air_date"`
	} `json:"results"`
}

type igdbGame struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	FirstReleaseDate int64  `json:"first_release_date"`
	Cover            struct {
		ImageID string `json:"image_id"`
	} `json:"cover"`
}

type igdbTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

type igdbTokenCache struct {
	mu        sync.Mutex
	value     string
	expiresAt time.Time
}

var aniListHTTPClient = &http.Client{
	Timeout: 12 * time.Second,
}

var tmdbHTTPClient = &http.Client{
	Timeout: 12 * time.Second,
}

var igdbHTTPClient = &http.Client{
	Timeout: 12 * time.Second,
}

var cachedIGDBToken igdbTokenCache

var cachedDiscoverResults = newDiscoverCache(2*time.Minute, 50)

func normalizeType(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "game", "games":
		return "game", true
	case "anime":
		return "anime", true
	case "movie", "movies":
		return "movie", true
	case "series":
		return "series", true
	default:
		return "", false
	}
}

func typeForFrontend(value string) string {
	switch value {
	case "game":
		return "Games"
	case "anime":
		return "Anime"
	case "movie":
		return "Movies"
	case "series":
		return "Series"
	default:
		return value
	}
}

func isValidStatusForType(mediaType string, status string) bool {
	switch mediaType {
	case "game":
		switch status {
		case "planned", "playing", "completed", "dropped", "on_hold":
			return true
		}
	case "anime", "movie", "series":
		switch status {
		case "planned", "watching", "completed", "dropped", "on_hold":
			return true
		}
	}
	return false
}

func calculateStats(rows []statsRow) LibraryStats {
	stats := LibraryStats{}
	var ratingTotal float64
	var ratingCount int
	for _, row := range rows {
		switch row.MediaType {
		case "game":
			stats.Games++
		case "anime":
			stats.Anime++
		case "movie":
			stats.Movies++
		case "series":
			stats.Series++
		}
		switch row.Status {
		case "completed":
			stats.Completed++
		case "planned":
			stats.Planned++
		case "playing", "watching":
			stats.InProgress++
		case "dropped":
			stats.Dropped++
		}
		if row.Rating != nil {
			ratingTotal += *row.Rating
			ratingCount++
		}
	}
	if ratingCount > 0 {
		average := ratingTotal / float64(ratingCount)
		stats.AverageRating = &average
	}
	return stats
}

func writeJSONBackup(w http.ResponseWriter, items []BackupItem) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="medialog-backup.json"`)
	return json.NewEncoder(w).Encode(items)
}

func writeCSVBackup(w http.ResponseWriter, items []BackupItem) error {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="medialog-backup.csv"`)
	writer := csv.NewWriter(w)
	if err := writer.Write([]string{"id", "title", "media_type", "rating", "cover_url", "source", "external_id", "release_year", "status", "notes", "created_at", "updated_at"}); err != nil {
		return err
	}
	for _, item := range items {
		rating, cover, externalID, year, notes := "", "", "", "", ""
		if item.Rating != nil {
			rating = strconv.FormatFloat(*item.Rating, 'f', -1, 64)
		}
		if item.CoverURL != nil {
			cover = *item.CoverURL
		}
		if item.ExternalID != nil {
			externalID = *item.ExternalID
		}
		if item.ReleaseYear != nil {
			year = strconv.Itoa(int(*item.ReleaseYear))
		}
		if item.Notes != nil {
			notes = *item.Notes
		}
		if err := writer.Write([]string{strconv.FormatInt(item.ID, 10), item.Title, item.MediaType, rating, cover, item.Source, externalID, year, item.Status, notes, item.CreatedAt.Format(time.RFC3339), item.UpdatedAt.Format(time.RFC3339)}); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func validImportItem(item *BackupItem) bool {
	item.Title = strings.TrimSpace(item.Title)
	item.MediaType = strings.ToLower(strings.TrimSpace(item.MediaType))
	item.Source = strings.ToLower(strings.TrimSpace(item.Source))
	item.Status = strings.ToLower(strings.TrimSpace(item.Status))
	if item.Notes != nil {
		value := strings.TrimSpace(*item.Notes)
		item.Notes = &value
	}
	if item.CoverURL != nil {
		value := strings.TrimSpace(*item.CoverURL)
		item.CoverURL = &value
	}
	if item.ExternalID != nil {
		value := strings.TrimSpace(*item.ExternalID)
		item.ExternalID = &value
	}
	if item.Title == "" || !isValidStatusForType(item.MediaType, item.Status) {
		return false
	}
	if item.Rating != nil && (*item.Rating < 0 || *item.Rating > 5) {
		return false
	}
	if item.ReleaseYear != nil && (*item.ReleaseYear < 1800 || *item.ReleaseYear > 2200) {
		return false
	}
	switch item.Source {
	case "igdb", "tmdb", "anilist", "manual":
	default:
		return false
	}
	if item.Source == "igdb" && (item.MediaType != "game" || item.ExternalID == nil || *item.ExternalID == "") {
		return false
	}
	if item.Source == "anilist" && (item.MediaType != "anime" || item.ExternalID == nil || *item.ExternalID == "") {
		return false
	}
	if item.Source == "tmdb" && ((item.MediaType != "movie" && item.MediaType != "series") || item.ExternalID == nil || *item.ExternalID == "") {
		return false
	}
	return true
}

func (s postgresBackupImporter) BeginBackupImport(ctx context.Context) (backupImportTx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return postgresBackupImportTx{tx: tx}, nil
}

func (s postgresBackupImportTx) InsertBackupItem(ctx context.Context, item BackupItem) (bool, error) {
	var rating any
	if item.Rating != nil {
		rating = *item.Rating
	}
	var cover, externalID, year, notes any
	if item.CoverURL != nil && *item.CoverURL != "" {
		cover = *item.CoverURL
	}
	if item.ExternalID != nil && *item.ExternalID != "" {
		externalID = *item.ExternalID
	}
	if item.ReleaseYear != nil {
		year = *item.ReleaseYear
	}
	if item.Notes != nil && *item.Notes != "" {
		notes = *item.Notes
	}
	result, err := s.tx.ExecContext(ctx, `
		INSERT INTO public.items (title, media_type, rating, cover_url, source, external_id, release_year, status, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (source, external_id) DO NOTHING
	`, item.Title, item.MediaType, rating, cover, item.Source, externalID, year, item.Status, notes)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func (s postgresBackupImportTx) Commit() error   { return s.tx.Commit() }
func (s postgresBackupImportTx) Rollback() error { return s.tx.Rollback() }

func importBackupHandler(importer backupImporter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 5<<20))
		decoder.DisallowUnknownFields()
		var items []BackupItem
		if err := decoder.Decode(&items); err != nil {
			http.Error(w, "Invalid backup file", http.StatusBadRequest)
			return
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid backup file", http.StatusBadRequest)
			return
		}
		for index := range items {
			if !validImportItem(&items[index]) {
				http.Error(w, "Backup contains an invalid item", http.StatusBadRequest)
				return
			}
		}
		tx, err := importer.BeginBackupImport(r.Context())
		if err != nil {
			log.Println("Begin backup import:", err)
			http.Error(w, "Could not import backup", http.StatusInternalServerError)
			return
		}
		committed := false
		defer func() {
			if !committed {
				_ = tx.Rollback()
			}
		}()
		summary := ImportSummary{}
		for _, item := range items {
			inserted, err := tx.InsertBackupItem(r.Context(), item)
			if err != nil {
				log.Println("Import backup item:", err)
				http.Error(w, "Could not import backup", http.StatusInternalServerError)
				return
			}
			if inserted {
				summary.Imported++
			} else {
				summary.Skipped++
			}
		}
		if err := tx.Commit(); err != nil {
			log.Println("Commit backup import:", err)
			http.Error(w, "Could not import backup", http.StatusInternalServerError)
			return
		}
		committed = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(summary)
	}
}

func (s postgresItemUpdateStore) ItemType(ctx context.Context, id int64) (string, error) {
	var mediaType string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT media_type FROM public.items WHERE id = $1`,
		id,
	).Scan(&mediaType)
	return mediaType, err
}

func (s postgresItemUpdateStore) UpdateItem(
	ctx context.Context,
	id int64,
	input UpdateItemRequest,
) (Item, error) {
	var item Item
	var mediaType string
	var rating sql.NullFloat64
	var cover sql.NullString
	var notes sql.NullString
	err := s.db.QueryRowContext(ctx, `
		UPDATE public.items
		SET rating = $1,
			status = $2,
			notes = NULLIF($3, ''),
			updated_at = NOW()
		WHERE id = $4
		RETURNING id, title, media_type, rating, cover_url, status, notes
	`, *input.Rating, input.Status, input.Notes, id).Scan(
		&item.ID,
		&item.Title,
		&mediaType,
		&rating,
		&cover,
		&item.Status,
		&notes,
	)
	if err != nil {
		return Item{}, err
	}

	item.Type = typeForFrontend(mediaType)
	if rating.Valid {
		item.Rating = &rating.Float64
	}
	if cover.Valid {
		item.Cover = cover.String
	}
	if notes.Valid {
		item.Notes = notes.String
	}
	return item, nil
}

func updateItemHandler(store itemUpdateStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		idText := strings.TrimPrefix(r.URL.Path, "/api/items/")
		if idText == "" || strings.Contains(idText, "/") {
			http.Error(w, "Invalid item ID", http.StatusBadRequest)
			return
		}

		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Invalid item ID", http.StatusBadRequest)
			return
		}

		var input UpdateItemRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "Invalid JSON body", http.StatusBadRequest)
			return
		}

		if input.Rating == nil || *input.Rating < 0 || *input.Rating > 5 {
			http.Error(w, "rating must be between 0 and 5", http.StatusBadRequest)
			return
		}
		input.Status = strings.ToLower(strings.TrimSpace(input.Status))
		input.Notes = strings.TrimSpace(input.Notes)

		mediaType, err := store.ItemType(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, errItemNotFound) {
			http.Error(w, "Item not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Println("Read item type:", err)
			http.Error(w, "Could not update item", http.StatusInternalServerError)
			return
		}
		if !isValidStatusForType(mediaType, input.Status) {
			http.Error(w, "invalid status for item type", http.StatusBadRequest)
			return
		}

		item, err := store.UpdateItem(r.Context(), id, input)
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, errItemNotFound) {
			http.Error(w, "Item not found", http.StatusNotFound)
			return
		}
		if err != nil {
			log.Println("Update item:", err)
			http.Error(w, "Could not update item", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(item); err != nil {
			log.Println("Encode updated item:", err)
		}
	}
}

func normalizeDiscoverType(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "all":
		return "All", true
	case "games":
		return "Games", true
	case "anime":
		return "Anime", true
	case "movies":
		return "Movies", true
	case "series":
		return "Series", true
	default:
		return "", false
	}
}

func discoverSectionsForType(discoverType string) []string {
	if discoverType == "All" {
		return []string{"Anime", "Movies", "Series", "Games"}
	}
	return []string{discoverType}
}

func newDiscoverCache(ttl time.Duration, maxEntries int) *discoverCache {
	return &discoverCache{
		entries:    make(map[string]discoverCacheEntry),
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
	}
}

func cloneDiscoverSections(sections map[string]DiscoverSection) map[string]DiscoverSection {
	copySections := make(map[string]DiscoverSection, len(sections))
	for name, section := range sections {
		items := append([]DiscoverItem(nil), section.Items...)
		copySections[name] = DiscoverSection{Items: items, Error: section.Error}
	}
	return copySections
}

func (c *discoverCache) get(key string) (map[string]DiscoverSection, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if c.now().Sub(entry.CreatedAt) >= c.ttl {
		delete(c.entries, key)
		return nil, false
	}
	return cloneDiscoverSections(entry.Sections), true
}

func (c *discoverCache) put(key string, sections map[string]DiscoverSection) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.maxEntries <= 0 || c.ttl <= 0 {
		return
	}
	if len(c.entries) >= c.maxEntries {
		var oldestKey string
		var oldestTime time.Time
		for existingKey, entry := range c.entries {
			if oldestKey == "" || entry.CreatedAt.Before(oldestTime) {
				oldestKey = existingKey
				oldestTime = entry.CreatedAt
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = discoverCacheEntry{
		Sections:  cloneDiscoverSections(sections),
		CreatedAt: c.now(),
	}
}

func searchAniList(
	ctx context.Context,
	db *sql.DB,
	search string,
) ([]DiscoverItem, string) {
	const searchQuery = `
		query ($search: String!) {
			Page(page: 1, perPage: 10) {
				media(
					search: $search,
					type: ANIME,
					sort: POPULARITY_DESC,
					isAdult: false
				) {
					id
					title {
						english
						romaji
					}
					coverImage {
						large
					}
					startDate {
						year
					}
				}
			}
		}
	`

	const popularQuery = `
		query {
			Page(page: 1, perPage: 10) {
				media(
					type: ANIME,
					sort: POPULARITY_DESC,
					isAdult: false
				) {
					id
					title {
						english
						romaji
					}
					coverImage {
						large
					}
					startDate {
						year
					}
				}
			}
		}
	`

	payload := map[string]any{
		"query": popularQuery,
	}

	if search != "" {
		payload["query"] = searchQuery
		payload["variables"] = map[string]string{
			"search": search,
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, "Could not prepare AniList request."
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"https://graphql.anilist.co",
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, "Could not create AniList request."
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := aniListHTTPClient.Do(req)
	if err != nil {
		log.Println("AniList request:", err)
		return nil, "Could not reach AniList. Try again."
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "AniList rate limit reached. Please wait before trying again."
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Println("AniList returned HTTP status:", resp.Status)
		return nil, "AniList search is temporarily unavailable."
	}

	var result aniListResponse
	if err := json.NewDecoder(
		io.LimitReader(resp.Body, 2<<20),
	).Decode(&result); err != nil {
		log.Println("Decode AniList response:", err)
		return nil, "Could not read AniList results."
	}

	if len(result.Errors) > 0 {
		log.Println("AniList GraphQL error:", result.Errors[0].Message)
		return nil, "AniList could not complete the search."
	}

	rows, err := db.QueryContext(ctx, `
		SELECT external_id
		FROM public.items
		WHERE source = 'anilist'
		  AND external_id IS NOT NULL
	`)
	if err != nil {
		log.Println("Read AniList IDs from library:", err)
		return nil, "Could not check your existing library."
	}
	defer rows.Close()

	addedIDs := make(map[string]bool)

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			log.Println("Read saved AniList ID:", err)
			return nil, "Could not check your existing library."
		}
		addedIDs[id] = true
	}

	if err := rows.Err(); err != nil {
		log.Println("Iterate saved AniList IDs:", err)
		return nil, "Could not check your existing library."
	}

	items := make([]DiscoverItem, 0, len(result.Data.Page.Media))

	for _, anime := range result.Data.Page.Media {
		title := strings.TrimSpace(anime.Title.English)
		if title == "" {
			title = anime.Title.Romaji
		}

		year := ""
		if anime.StartDate.Year != nil {
			year = strconv.Itoa(*anime.StartDate.Year)
		}

		externalID := strconv.FormatInt(anime.ID, 10)

		items = append(items, DiscoverItem{
			Title:      title,
			Cover:      anime.CoverImage.Large,
			Year:       year,
			Added:      addedIDs[externalID],
			Source:     "anilist",
			ExternalID: externalID,
		})
	}

	return items, ""
}

func searchTMDB(
	ctx context.Context,
	db *sql.DB,
	apiKey string,
	mediaType string,
	search string,
) ([]DiscoverItem, string) {
	if apiKey == "" {
		return nil, "TMDB_API_KEY is not configured."
	}

	endpoint := "movie"
	titleField := func(result struct {
		ID           int64  `json:"id"`
		Title        string `json:"title"`
		Name         string `json:"name"`
		PosterPath   string `json:"poster_path"`
		ReleaseDate  string `json:"release_date"`
		FirstAirDate string `json:"first_air_date"`
	}) (string, string) {
		return result.Title, result.ReleaseDate
	}

	if mediaType == "series" {
		endpoint = "tv"
		titleField = func(result struct {
			ID           int64  `json:"id"`
			Title        string `json:"title"`
			Name         string `json:"name"`
			PosterPath   string `json:"poster_path"`
			ReleaseDate  string `json:"release_date"`
			FirstAirDate string `json:"first_air_date"`
		}) (string, string) {
			return result.Name, result.FirstAirDate
		}
	}

	path := "/3/" + endpoint + "/popular"
	values := url.Values{
		"api_key":  {apiKey},
		"language": {"en-US"},
		"page":     {"1"},
	}
	if search != "" {
		path = "/3/search/" + endpoint
		values.Set("query", search)
		values.Set("include_adult", "false")
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		"https://api.themoviedb.org"+path+"?"+values.Encode(),
		nil,
	)
	if err != nil {
		return nil, "Could not create TMDB request."
	}
	req.Header.Set("Accept", "application/json")

	resp, err := tmdbHTTPClient.Do(req)
	if err != nil {
		log.Println("TMDB request:", err)
		return nil, "Could not reach TMDB. Try again."
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "TMDB rate limit reached. Please wait before trying again."
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		log.Println("TMDB returned HTTP status:", resp.Status)
		return nil, "TMDB search is temporarily unavailable."
	}

	var result tmdbResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		log.Println("Decode TMDB response:", err)
		return nil, "Could not read TMDB results."
	}

	rows, err := db.QueryContext(ctx, `
		SELECT external_id
		FROM public.items
		WHERE source = 'tmdb'
		  AND external_id IS NOT NULL
	`)
	if err != nil {
		log.Println("Read TMDB IDs from library:", err)
		return nil, "Could not check your existing library."
	}
	defer rows.Close()

	addedIDs := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			log.Println("Read saved TMDB ID:", err)
			return nil, "Could not check your existing library."
		}
		addedIDs[id] = true
	}
	if err := rows.Err(); err != nil {
		log.Println("Iterate saved TMDB IDs:", err)
		return nil, "Could not check your existing library."
	}

	items := make([]DiscoverItem, 0, len(result.Results))
	for _, media := range result.Results {
		title, date := titleField(media)
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}

		year := ""
		if len(date) >= 4 {
			year = date[:4]
		}

		externalID := mediaType + ":" + strconv.FormatInt(media.ID, 10)
		cover := ""
		if media.PosterPath != "" {
			cover = "https://image.tmdb.org/t/p/w500" + media.PosterPath
		}

		items = append(items, DiscoverItem{
			Title:      title,
			Cover:      cover,
			Year:       year,
			Added:      addedIDs[externalID],
			Source:     "tmdb",
			ExternalID: externalID,
		})
	}

	return items, ""
}

func getIGDBAccessToken(
	ctx context.Context,
	clientID string,
	clientSecret string,
) (string, string) {
	if clientID == "" || clientSecret == "" {
		return "", "IGDB credentials are not configured."
	}

	cachedIGDBToken.mu.Lock()
	defer cachedIGDBToken.mu.Unlock()

	if cachedIGDBToken.value != "" && time.Until(cachedIGDBToken.expiresAt) > time.Minute {
		return cachedIGDBToken.value, ""
	}

	form := url.Values{
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"grant_type":    {"client_credentials"},
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"https://id.twitch.tv/oauth2/token",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return "", "Could not create IGDB authorization request."
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := igdbHTTPClient.Do(req)
	if err != nil {
		log.Println("IGDB authorization request:", err)
		return "", "Could not authorize with IGDB. Try again."
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		log.Println("IGDB authorization returned HTTP status:", resp.Status)
		return "", "Could not authorize with IGDB."
	}

	var token igdbTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token); err != nil {
		log.Println("Decode IGDB authorization response:", err)
		return "", "Could not read IGDB authorization response."
	}
	if token.AccessToken == "" || token.ExpiresIn <= 0 {
		return "", "Could not authorize with IGDB."
	}

	cachedIGDBToken.value = token.AccessToken
	cachedIGDBToken.expiresAt = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return cachedIGDBToken.value, ""
}

func searchIGDB(
	ctx context.Context,
	db *sql.DB,
	clientID string,
	clientSecret string,
	search string,
) ([]DiscoverItem, string) {
	accessToken, errMessage := getIGDBAccessToken(ctx, clientID, clientSecret)
	if errMessage != "" {
		return nil, errMessage
	}

	query := "fields name,cover.image_id,first_release_date; sort total_rating_count desc; limit 10;"
	if search != "" {
		escapedSearch := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(search)
		query = `fields name,cover.image_id,first_release_date; search "` + escapedSearch + `"; limit 10;`
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"https://api.igdb.com/v4/games",
		strings.NewReader(query),
	)
	if err != nil {
		return nil, "Could not create IGDB request."
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Client-ID", clientID)
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := igdbHTTPClient.Do(req)
	if err != nil {
		log.Println("IGDB request:", err)
		return nil, "Could not reach IGDB. Try again."
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "IGDB rate limit reached. Please wait before trying again."
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		log.Println("IGDB returned HTTP status:", resp.Status)
		return nil, "IGDB search is temporarily unavailable."
	}

	var games []igdbGame
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&games); err != nil {
		log.Println("Decode IGDB response:", err)
		return nil, "Could not read IGDB results."
	}

	rows, err := db.QueryContext(ctx, `
		SELECT external_id
		FROM public.items
		WHERE source = 'igdb'
		  AND external_id IS NOT NULL
	`)
	if err != nil {
		log.Println("Read IGDB IDs from library:", err)
		return nil, "Could not check your existing library."
	}
	defer rows.Close()

	addedIDs := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			log.Println("Read saved IGDB ID:", err)
			return nil, "Could not check your existing library."
		}
		addedIDs[id] = true
	}
	if err := rows.Err(); err != nil {
		log.Println("Iterate saved IGDB IDs:", err)
		return nil, "Could not check your existing library."
	}

	items := make([]DiscoverItem, 0, len(games))
	for _, game := range games {
		title := strings.TrimSpace(game.Name)
		if title == "" {
			continue
		}

		externalID := strconv.FormatInt(game.ID, 10)
		year := ""
		if game.FirstReleaseDate > 0 {
			year = strconv.Itoa(time.Unix(game.FirstReleaseDate, 0).UTC().Year())
		}

		cover := ""
		if game.Cover.ImageID != "" {
			cover = "https://images.igdb.com/igdb/image/upload/t_cover_big/" + game.Cover.ImageID + ".jpg"
		}

		items = append(items, DiscoverItem{
			Title:      title,
			Cover:      cover,
			Year:       year,
			Added:      addedIDs[externalID],
			Source:     "igdb",
			ExternalID: externalID,
		})
	}

	return items, ""
}

func environmentDiscoverProviders() discoverProviders {
	return discoverProviders{
		Anime: searchAniList,
		Movies: func(ctx context.Context, db *sql.DB, search string) ([]DiscoverItem, string) {
			return searchTMDB(ctx, db, strings.TrimSpace(os.Getenv("TMDB_API_KEY")), "movie", search)
		},
		Series: func(ctx context.Context, db *sql.DB, search string) ([]DiscoverItem, string) {
			return searchTMDB(ctx, db, strings.TrimSpace(os.Getenv("TMDB_API_KEY")), "series", search)
		},
		Games: func(ctx context.Context, db *sql.DB, search string) ([]DiscoverItem, string) {
			return searchIGDB(
				ctx,
				db,
				strings.TrimSpace(os.Getenv("IGDB_CLIENT_ID")),
				strings.TrimSpace(os.Getenv("IGDB_CLIENT_SECRET")),
				search,
			)
		},
	}
}

func (p discoverProviders) providerForSection(section string) discoverProvider {
	switch section {
	case "Anime":
		return p.Anime
	case "Movies":
		return p.Movies
	case "Series":
		return p.Series
	case "Games":
		return p.Games
	default:
		return nil
	}
}

func discoverHandler(db *sql.DB) http.HandlerFunc {
	return discoverHandlerWithProviders(db, environmentDiscoverProviders(), cachedDiscoverResults)
}

func newLocalServer(handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              "0.0.0.0:8080",
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func discoverHandlerWithProviders(
	db *sql.DB,
	providers discoverProviders,
	cache *discoverCache,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		search := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(search)) > 100 {
			http.Error(w, "Search query is too long", http.StatusBadRequest)
			return
		}

		discoverType, ok := normalizeDiscoverType(r.URL.Query().Get("type"))
		if !ok {
			http.Error(w, "Invalid discover type", http.StatusBadRequest)
			return
		}

		cacheKey := discoverType + "\x00" + search
		if cache != nil {
			if response, ok := cache.get(cacheKey); ok {
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(response); err != nil {
					log.Println("Encode cached discover response:", err)
				}
				return
			}
		}

		response := make(map[string]DiscoverSection)
		hasError := false
		for _, section := range discoverSectionsForType(discoverType) {
			provider := providers.providerForSection(section)
			if provider == nil {
				response[section] = DiscoverSection{Error: "Discover provider is unavailable."}
				hasError = true
				continue
			}

			items, errMessage := provider(r.Context(), db, search)
			response[section] = DiscoverSection{Items: items, Error: errMessage}
			if errMessage != "" {
				hasError = true
			}
		}

		if !hasError && cache != nil {
			cache.put(cacheKey, response)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(response); err != nil {
			log.Println("Encode discover response:", err)
		}
	}
}

func main() {
	if err := godotenv.Load("../.env"); err != nil {
		if err := godotenv.Load(".env"); err != nil {
			log.Fatal("Could not find .env in ../.env or ./.env")
		}
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL is not set")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		log.Fatal("Could not open database: ", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		log.Fatal("Could not connect to database: ", err)
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Go connected to PostgreSQL"))
	})

	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rows, err := db.QueryContext(r.Context(), `SELECT media_type, status, rating FROM public.items`)
		if err != nil {
			log.Println("Query stats:", err)
			http.Error(w, "Could not load stats", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		values := make([]statsRow, 0)
		for rows.Next() {
			var row statsRow
			var rating sql.NullFloat64
			if err := rows.Scan(&row.MediaType, &row.Status, &rating); err != nil {
				http.Error(w, "Could not read stats", http.StatusInternalServerError)
				return
			}
			if rating.Valid {
				row.Rating = &rating.Float64
			}
			values = append(values, row)
		}
		if err := rows.Err(); err != nil {
			http.Error(w, "Could not read stats", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(calculateStats(values))
	})

	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		format := r.URL.Query().Get("format")
		if format != "json" && format != "csv" {
			http.Error(w, "format must be json or csv", http.StatusBadRequest)
			return
		}
		rows, err := db.QueryContext(r.Context(), `SELECT id, title, media_type, rating, cover_url, source, external_id, release_year, status, notes, created_at, updated_at FROM public.items ORDER BY created_at DESC, id DESC`)
		if err != nil {
			log.Println("Query backup:", err)
			http.Error(w, "Could not export library", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		items := make([]BackupItem, 0)
		for rows.Next() {
			var item BackupItem
			var rating sql.NullFloat64
			var cover, externalID, notes sql.NullString
			var year sql.NullInt16
			if err := rows.Scan(&item.ID, &item.Title, &item.MediaType, &rating, &cover, &item.Source, &externalID, &year, &item.Status, &notes, &item.CreatedAt, &item.UpdatedAt); err != nil {
				http.Error(w, "Could not export library", http.StatusInternalServerError)
				return
			}
			if rating.Valid {
				item.Rating = &rating.Float64
			}
			if cover.Valid {
				item.CoverURL = &cover.String
			}
			if externalID.Valid {
				item.ExternalID = &externalID.String
			}
			if year.Valid {
				item.ReleaseYear = &year.Int16
			}
			if notes.Valid {
				item.Notes = &notes.String
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			http.Error(w, "Could not export library", http.StatusInternalServerError)
			return
		}
		var writeErr error
		if format == "json" {
			writeErr = writeJSONBackup(w, items)
		} else {
			writeErr = writeCSVBackup(w, items)
		}
		if writeErr != nil {
			log.Println("Write backup:", writeErr)
		}
	})
	mux.HandleFunc("/api/import", importBackupHandler(postgresBackupImporter{db: db}))

	mux.HandleFunc("/api/items", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			rows, err := db.QueryContext(r.Context(), `
				SELECT id, title, media_type, rating, cover_url, status, notes, created_at
				FROM public.items
				ORDER BY created_at DESC, id DESC
			`)
			if err != nil {
				log.Println("Query items:", err)
				http.Error(w, "Could not load items", http.StatusInternalServerError)
				return
			}
			defer rows.Close()

			items := make([]Item, 0)

			for rows.Next() {
				var item Item
				var mediaType string
				var rating sql.NullFloat64
				var cover sql.NullString
				var notes sql.NullString

				if err := rows.Scan(
					&item.ID,
					&item.Title,
					&mediaType,
					&rating,
					&cover,
					&item.Status,
					&notes,
					&item.CreatedAt,
				); err != nil {
					log.Println("Read item:", err)
					http.Error(w, "Could not read items", http.StatusInternalServerError)
					return
				}

				item.Type = typeForFrontend(mediaType)

				if rating.Valid {
					item.Rating = &rating.Float64
				}
				if cover.Valid {
					item.Cover = cover.String
				}
				if notes.Valid {
					item.Notes = notes.String
				}

				items = append(items, item)
			}

			if err := rows.Err(); err != nil {
				log.Println("Iterate items:", err)
				http.Error(w, "Could not read items", http.StatusInternalServerError)
				return
			}

			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(items); err != nil {
				log.Println("Encode items:", err)
			}

		case http.MethodPost:
			var input CreateItemRequest

			decoder := json.NewDecoder(
				http.MaxBytesReader(w, r.Body, 1<<20),
			)
			decoder.DisallowUnknownFields()

			if err := decoder.Decode(&input); err != nil {
				http.Error(w, "Invalid JSON body", http.StatusBadRequest)
				return
			}

			input.Title = strings.TrimSpace(input.Title)
			if input.Title == "" {
				http.Error(w, "title is required", http.StatusBadRequest)
				return
			}

			mediaType, ok := normalizeType(input.Type)
			if !ok {
				http.Error(
					w,
					"type must be Games, Anime, Movies, or Series",
					http.StatusBadRequest,
				)
				return
			}

			if input.Rating == nil || *input.Rating < 0 || *input.Rating > 5 {
				http.Error(w, "rating must be between 0 and 5", http.StatusBadRequest)
				return
			}

			input.Status = strings.ToLower(strings.TrimSpace(input.Status))
			if input.Status == "" {
				input.Status = "completed"
			}
			if !isValidStatusForType(mediaType, input.Status) {
				http.Error(w, "invalid status for item type", http.StatusBadRequest)
				return
			}
			input.Notes = strings.TrimSpace(input.Notes)

			input.Source = strings.ToLower(strings.TrimSpace(input.Source))
			if input.Source == "" {
				input.Source = "manual"
			}

			switch input.Source {
			case "igdb", "tmdb", "anilist", "manual":
			default:
				http.Error(w, "invalid source", http.StatusBadRequest)
				return
			}

			var externalID any
			externalIDValue := strings.TrimSpace(input.ExternalID)
			if input.Source == "anilist" {
				if mediaType != "anime" {
					http.Error(w, "AniList items must be Anime", http.StatusBadRequest)
					return
				}
				if externalIDValue == "" {
					http.Error(w, "AniList items require an externalId", http.StatusBadRequest)
					return
				}
			}
			if input.Source == "tmdb" {
				if mediaType != "movie" && mediaType != "series" {
					http.Error(w, "TMDB items must be Movies or Series", http.StatusBadRequest)
					return
				}
				if externalIDValue == "" {
					http.Error(w, "TMDB items require an externalId", http.StatusBadRequest)
					return
				}
			}
			if input.Source == "igdb" {
				if mediaType != "game" {
					http.Error(w, "IGDB items must be Games", http.StatusBadRequest)
					return
				}
				if externalIDValue == "" {
					http.Error(w, "IGDB items require an externalId", http.StatusBadRequest)
					return
				}
			}

			if externalIDValue != "" {
				externalID = externalIDValue
			}

			var id int64
			err := db.QueryRowContext(r.Context(), `
				INSERT INTO public.items
					(title, media_type, rating, cover_url, source, external_id, status, notes)
				VALUES
					($1, $2, $3, NULLIF($4, ''), $5, $6, $7, NULLIF($8, ''))
				RETURNING id
			`,
				input.Title,
				mediaType,
				*input.Rating,
				strings.TrimSpace(input.CoverURL),
				input.Source,
				externalID,
				input.Status,
				input.Notes,
			).Scan(&id)

			if err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23505" {
					http.Error(w, "Already in your list.", http.StatusConflict)
					return
				}

				log.Println("Insert item:", err)
				http.Error(w, "Could not save item", http.StatusInternalServerError)
				return
			}

			response := Item{
				ID:     id,
				Title:  input.Title,
				Type:   typeForFrontend(mediaType),
				Rating: input.Rating,
				Cover:  strings.TrimSpace(input.CoverURL),
				Status: input.Status,
				Notes:  input.Notes,
			}

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)

			if err := json.NewEncoder(w).Encode(response); err != nil {
				log.Println("Encode created item:", err)
			}

		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/items/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			updateItemHandler(postgresItemUpdateStore{db: db})(w, r)
			return
		}
		if r.Method != http.MethodDelete {
			w.Header().Set("Allow", "DELETE, PUT")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		idText := strings.TrimPrefix(r.URL.Path, "/api/items/")
		if idText == "" || strings.Contains(idText, "/") {
			http.Error(w, "Invalid item ID", http.StatusBadRequest)
			return
		}

		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Invalid item ID", http.StatusBadRequest)
			return
		}

		result, err := db.ExecContext(
			r.Context(),
			`DELETE FROM public.items WHERE id = $1`,
			id,
		)
		if err != nil {
			log.Println("Delete item:", err)
			http.Error(w, "Could not delete item", http.StatusInternalServerError)
			return
		}

		rowsAffected, err := result.RowsAffected()
		if err != nil {
			log.Println("Check deleted item:", err)
			http.Error(w, "Could not confirm deletion", http.StatusInternalServerError)
			return
		}

		if rowsAffected == 0 {
			http.Error(w, "Item not found", http.StatusNotFound)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/api/discover", discoverHandler(db))
	mux.Handle("/", http.FileServer(http.Dir("../Frontend")))

	server := newLocalServer(mux)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	go func() {
		<-stop
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Println("Server shutdown:", err)
		}
	}()

	log.Println("Database connected. Server running at http://localhost:8080")
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal("Server error:", err)
	}
}
