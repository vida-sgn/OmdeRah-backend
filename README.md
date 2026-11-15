# OmdeRah Backend

Minimal API for the OmdeRah wholesale marketplace.

- **Go standard library only** — `net/http` with method-based routing, no framework.
- **SQLite** via [`modernc.org/sqlite`](https://pkg.go.dev/modernc.org/sqlite) — pure Go, so **no CGO** and no gcc required.
- Go **1.27**.

## Run

```bash
cd backend
go run .
```

The server listens on **http://localhost:8080**.

On the first start it creates `backend/omderah.db` (gitignored, kept as a local file)
and seeds the `categories` table with the eight categories shown on the home page.
Later starts are no-ops — existing rows are left untouched.

To use a different database file:

```bash
OMDERAH_DB=./tmp/dev.db go run .
```

## Endpoints

| Method | Path              | Description                                              |
| ------ | ----------------- | -------------------------------------------------------- |
| GET    | `/health`         | Liveness probe: `{"status":"ok"}`.                        |
| GET    | `/api/categories` | All categories read from SQLite, in display order.        |

```console
$ curl http://localhost:8080/health
{"status":"ok"}

$ curl http://localhost:8080/api/categories
[{"id":1,"slug":"agriculture-food","title":"کشاورزی و غذایی","product_count":23000}, ...]
```

`product_count` is a JSON number; the home page renders the same values as
formatted Persian text (`۲۳,۰۰۰ کالا`).

## CORS

`http://localhost:3000` (the Next.js dev server) is the only allowed origin, with
`GET`, `POST` and `OPTIONS` methods. `OPTIONS` preflights are answered with `204`.
Requests from any other origin simply receive no CORS headers.

## Layout

```
backend/
├── main.go              # HTTP server, routing, CORS, JSON responses
├── internal/db/db.go    # SQLite connection, schema and seed data
├── omderah.db           # created on first run (gitignored)
└── go.mod
```

## Notes

- Nothing in the Next.js app (`app/`, `components/`, `lib/`, `package.json`) is
  modified by this backend; it is additive.
- Errors are logged with `log` and returned as `{"error": "..."}` with a 500 status.
- `go build` artifacts (`*.exe`) and the database files are gitignored by
  `backend/.gitignore`, so they stay local.
