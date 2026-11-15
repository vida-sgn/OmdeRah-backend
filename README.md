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
no-ops — existing rows (including hand-edited ones) are left untouched. The
`users` and `otp_codes` tables start empty; rows appear as people log in.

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
| POST   | `/api/auth/send-otp` | Request a 4-digit login code (see below).                     |
| POST   | `/api/auth/verify-otp` | Exchange a code for a JWT.                                 |
| GET    | `/api/auth/me`       | Caller account from the bearer token; `401` without one.       |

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

## Phone-OTP auth

Login is passwordless: the phone number is the identity, a 4-digit code proves
it and the answer is a JWT.

Normalisation matches the frontend (`lib/format.ts` + `AuthForm.tsx`): Persian
and Arabic-Indic digits are folded to ASCII, every non-digit is dropped, all
leading zeros are stripped and the result must be ten digits starting with 9 —
`09123456789` and `۰۹۱۲۳۴۵۶۷۸۹` both become `9123456789`.

Roles are `buyer` and `seller`. The login form's second tab is called
`supplier` (`AuthForm.tsx`), so `send-otp` also accepts `"role":"supplier"`
as an **alias**: it is normalised to `seller` before validation, which means the
stored user role, the `send-otp` response and the JWT `role` claim are always
`buyer` or `seller` — never `supplier`.

```console
$ curl -X POST http://localhost:8080/api/auth/send-otp \
    -H 'Content-Type: application/json' \
    -d '{"phone":"09123456789","role":"buyer"}'
{"phone":"9123456789","role":"buyer","dev_code":"7379","expires_in_seconds":120}

$ curl -X POST http://localhost:8080/api/auth/verify-otp \
    -H 'Content-Type: application/json' \
    -d '{"phone":"09123456789","code":"7379"}'
{"token":"eyJhbGciOiJIUzI1NiIs…","user":{"id":1,"phone":"9123456789","role":"buyer"}}

$ curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/auth/me
{"id":1,"phone":"9123456789","role":"buyer"}
```

| Rule         | Behaviour                                                                                        |
| ------------ | ------------------------------------------------------------------------------------------------ |
| Code         | 4 digits from `crypto/rand`, valid for **2 minutes** (the frontend resend countdown).             |
| Resend       | A new code marks every older unused code of that phone as used, so only the newest one verifies.  |
| Rate limit   | At most **5 codes per phone per hour**; a sixth request answers `429 {"error":"too many code requests, try again later"}`. |
| Wrong code   | `401 {"error":"invalid code"}`; the fifth wrong guess kills the code.                            |
| Expired code | `410 {"error":"code expired"}`.                                                                  |
| First login  | Creates the user with the role the code was issued for.                                            |
| Later logins | An existing user keeps its original role, whatever role was requested.                             |
| Token        | HS256 JWT, 7-day expiry, claims `user_id`, `phone`, `role` (plus `sub`, `iat`, `exp`).              |

### ⚠️ `dev_code` is development-only

No SMS provider is wired yet, so `send-otp` returns the code in the response as
`dev_code`. **Delete that field (and `sendOTPResponse.DevCode`) as soon as SMS
delivery is connected** — while it exists, anyone can log in as any phone number.

### `JWT_SECRET`

```bash
JWT_SECRET=$(openssl rand -hex 32) go run .
```

When `JWT_SECRET` is unset the server signs with `dev-secret-change-me` and logs
a warning at startup. **Production must set `JWT_SECRET`**: with the default
secret anybody can forge a token for any account.

## CORS

`http://localhost:3000` (the Next.js dev server) is the only allowed origin, with
`GET`, `POST` and `OPTIONS` methods and the `Content-Type` plus `Authorization`
request headers. `OPTIONS` preflights are answered with `204`. Requests from any
other origin simply receive no CORS headers.

## Layout

```
backend/
├── main.go              # HTTP server, routing, CORS, auth middleware, JSON helpers
├── api_products.go      # /api/products handlers
├── api_suppliers.go     # /api/suppliers handlers
├── api_auth.go          # /api/auth handlers (OTP issue/verify, me)
├── internal/auth/       # phone normalisation, role check, JWT issue/verify
├── internal/db/db.go    # SQLite connection, schema, migration runner
├── internal/db/*.go     # categories.go / products.go / suppliers.go / auth.go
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
- `GET /api/auth/me` is wrapped by `authRequired` in `main.go`; later protected
  routes reuse that middleware and read the claims with `claimsFrom(ctx)`.
- JWTs are stateless: logging out is a client-side token drop, and there is no
  refresh token yet (the token simply expires after 7 days).
- `otp_codes` rows are kept as an audit trail of logins and rate-limit counters;
  there is no cleanup job yet.
