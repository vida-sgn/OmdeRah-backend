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
and seeds three tables from the frontend data:

| Table        | Rows | Source                                                                        |
| ------------ | ---- | ----------------------------------------------------------------------------- |
| `categories` | 8    | `app/(main)/page.tsx`                                                          |
| `products`   | 9    | `components/search/SearchResults.tsx` (ids 1-6) + `app/(main)/page.tsx` (ids 7-9) |
| `suppliers`  | 3    | `app/(main)/page.tsx`                                                          |

Every seeder uses `INSERT … ON CONFLICT (id) DO NOTHING`, so later starts are
no-ops — existing rows (including hand-edited ones) are left untouched.

To use a different database file:

```bash
OMDERAH_DB=./tmp/dev.db go run .
```

## Endpoints

| Method | Path                 | Description                                                 |
| ------ | -------------------- | ----------------------------------------------------------- |
| GET    | `/health`            | Liveness probe: `{"status":"ok"}`.                           |
| GET    | `/api/categories`    | All categories read from SQLite, in display order.           |
| GET    | `/api/products`      | Paged product list with filters (see below).                 |
| GET    | `/api/products/{id}` | One product; `404` `{"error":"product not found"}` if unknown. |
| GET    | `/api/suppliers`     | Paged supplier list.                                         |
| GET    | `/api/suppliers/{id}`| Supplier **plus its `products`**; `404` if unknown.            |

```console
$ curl http://localhost:8080/health
{"status":"ok"}

$ curl http://localhost:8080/api/categories
[{"id":1,"slug":"agriculture-food","title":"کشاورزی و غذایی","product_count":23000}, ...]
```

`product_count` is a JSON number; the home page renders the same values as
formatted Persian text (`۲۳,۰۰۰ کالا`).

### List envelope

`/api/products` and `/api/suppliers` return:

```json
{"items":[ ... ],"total":9,"page":1,"per_page":12,"total_pages":1}
```

`per_page` defaults to **12** and is capped at 100; `page` defaults to 1.

### `GET /api/products` query parameters

| Parameter      | Behaviour                                                                 |
| -------------- | ------------------------------------------------------------------------- |
| `q`            | Substring match on title, supplier name or province (like the frontend's `matchesQuery`). |
| `category`     | Accepted for forward compatibility; the seed rows carry no category.       |
| `province`     | Exact province match (`مازندران`).                                          |
| `min_price`    | `price_from >= value`.                                                     |
| `max_price`    | `price_from <= value`.                                                     |
| `min_order`    | Keeps `min_order_value <= value` (in kg); `none` disables the filter.        |
| `ready_to_ship`| `1`/`true` keeps ready-to-ship products only.                               |
| `sort`         | `relevant` (default, catalogue order), `cheapest`, `expensive`, `rating`.    |
| `page`, `per_page` | Pagination.                                                           |

`sort=relevant` is `id ASC`; `cheapest`/`expensive` order by `price_from`;
`rating` orders by `rating_value` descending.

## CORS

`http://localhost:3000` (the Next.js dev server) is the only allowed origin, with
`GET`, `POST` and `OPTIONS` methods. `OPTIONS` preflights are answered with `204`.
Requests from any other origin simply receive no CORS headers.

## Layout

```
backend/
├── main.go              # HTTP server, routing, CORS, JSON + pagination helpers
├── api_products.go      # /api/products handlers
├── api_suppliers.go     # /api/suppliers handlers
├── internal/db/db.go    # SQLite connection, schema, migration runner
├── internal/db/*.go     # categories.go / products.go / suppliers.go: types, queries, seeds
├── omderah.db           # created on first run (gitignored)
└── go.mod
```

## Notes

- Nothing in the Next.js app (`app/`, `components/`, `lib/`, `package.json`) is
  modified by this backend; it is additive.
- Errors are logged with `log` and returned as `{"error": "..."}` with a 4xx/5xx status.
- Products carry a denormalised `supplier_name`/`supplier_location` because the
  catalogue is a fixed seed; `/api/suppliers/{id}` links products by name.
- Seeding merges both frontend `PRODUCTS` arrays. ids 1-4 collide between the two
  arrays but describe different products, so the home-page-only entries keep their
  data and continue the id sequence as 7-9; the one true duplicate (home id 1) is folded
  into id 1.
- `go build` artifacts (`*.exe`) and the database files are gitignored by
  `backend/.gitignore`, so they stay local.
