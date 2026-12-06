package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

type item struct {
	ID          int        `json:"id"`
	Title	    string     `json:"title"`
	Type		string     `json:"type"`
	Rating      *float64   `json:"rating"`
	cover       string     `json:"cover"`
}

func main(){
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found")
	}
	
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL is not set in the environment variables")
	}

	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		log.Fatalf("Could not open database: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		log.Fatal("Could not connect to the database: ", err)
	}

	mux := htp.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		rows, err := db.QueryContext(r.Context(), `
		SELECT id, title, media_type, rating, cover_url
		FROM public.items
		ORDER BY created_at, id DESC
		`)
		if err != nil {
			log.Println("Query items: ", err)
			http.Error (w, "Could not load items", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := make([]item, 0)

		for rows.Next(){
			var item item
			var mediaType string
			var rating sql.NullFloat64
			var cover sql.NullString

			if err := rows.Scan(
				&item.ID,
				&item.Title,
				&mediaType,
				&rating,
				&cover,
			); err != nil {
				log.Println("Read item:", err)
				http.Error(w, "Couldn't read items", http.StatusInternalServerError)
				return
			}

			switch mediaType{
			case "game":
				item.Type = "game"
			case "movie":
				item.Type = "movie"
			case "anime":
				item.Type = "anime"
			case "series":
				item.Type = "series"
			default:
				item.Type = "mediaType"
			}

			if rating.Valid{
				
			}
		}

	 
	})
}