<div align="center">

# MediaLog

### A personal log for what you play and watch.

<img src="https://readme-typing-svg.demolab.com?font=JetBrains+Mono&size=17&duration=3000&pause=1000&color=8B949E&center=true&vCenter=true&width=480&lines=Games%2C+anime%2C+movies%2C+series;Keep+track+of+what+you+love;Your+media%2C+all+in+one+place" alt="Games, anime, movies, series Keep track of what you love Your media, all in one place" /> </div>

MediaLog keeps your games, anime, movies, and series in one place. Add what you have played or watched, give it a rating, and keep notes for yourself.

## What it does

- Search IGDB, AniList, and TMDB for titles.

- Track status, ratings, and personal notes.

- Filter and sort your library.

- View simple collection statistics.

- Export your library as JSON or CSV.

## Built with

HTML, CSS, and JavaScript · Go · PostgreSQL

## Run locally

1. Create a PostgreSQL database and apply the project's SQL schema/migrations.

1. Create a `.env` file using `.env.example` as a guide. Set `DATABASE_URL`, `TMDB_API_KEY`, `IGDB_CLIENT_ID`, and `IGDB_CLIENT_SECRET`.

1. Start the backend from its directory:

   ```
   go run .
   ```

1. Serve the `Frontend` folder over HTTP and route `/api` requests to the Go server at `http://localhost:8080`. Don't open `index.html` directly as a `file://` URL.

Run backend checks from the backend directory:

```
go test ./...
go vet ./...
```

## Note

MediaLog is currently a personal app without user authentication. Keep it private; don't expose the backend to the public internet as-is. Keep `.env` out of Git and never put API credentials in frontend code.
