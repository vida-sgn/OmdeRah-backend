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
| POST   | `/api/supplier-registrations` | Create (or return) the caller's supplier dossier.     |
| GET    | `/api/supplier-registrations/me` | Caller's dossier plus its documents; `404` if none. |
| GET    | `/api/supplier-registrations/{id}` | One dossier plus its documents (owner only).       |
| PATCH  | `/api/supplier-registrations/{id}/step1` | Overwrite the business/contact fields.        |
| PATCH  | `/api/supplier-registrations/{id}/step2` | Overwrite the licence-owner fields.           |
| PATCH  | `/api/supplier-registrations/{id}/step3` | Overwrite the warehouse address/coordinates. |
| POST   | `/api/supplier-registrations/{id}/documents` | Upload one licence/ID card (`multipart/form-data`). |
| POST   | `/api/supplier-registrations/{id}/submit` | Validate and submit a draft dossier.            |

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

## Supplier registration

The four screens of the supplier wizard
(`app/(auth)/supplier-register/page.tsx`, `…/legal-status`, `…/address`, `…/review`)
are mirrored by one dossier per account. Field names, required flags and limits
come from those pages plus `components/register/DocumentUpload.tsx`; nothing is
invented.

Every route sits behind `authRequired` **and** the `seller` role — the login
form's `supplier` tab already maps onto `seller`, so a `buyer` token answers
`403 {"error":"only seller accounts may register as suppliers"}`. A caller may
only ever touch its own dossier: a foreign id answers
`403 {"error":"the registration belongs to another account"}`.

```console
$ curl -X POST http://localhost:8080/api/supplier-registrations \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d '{"legal_name":"بازرگانی دانه‌گستر","business_type":"شرکت با مسئولیت محدود", …}'
{"id":1,"user_id":2,"status":"draft","legal_name":"بازرگانی دانه‌گستر", …,"documents":[]}
```

### Dossier shape

`POST` and every `PATCH` return the whole dossier; `submitted_at`,
`warehouse_lat` and `warehouse_lng` are `null` until they are set, and
`documents` is always an array:

```json
{
  "id": 1, "user_id": 2, "status": "draft",
  "legal_name": "…", "business_type": "…", "national_id": "…",
  "economic_code": "…", "chamber_reg_no": "…", "activity_field": "…",
  "representative_name": "…", "representative_role": "…",
  "representative_mobile": "…", "landline": "…",
  "owner_name": "…", "owner_national_code": "…",
  "province": "…", "city": "…", "address": "…", "warehouse_name": "…",
  "postal_code": "…", "warehouse_lat": 35.3542, "warehouse_lng": 51.2841,
  "submitted_at": null, "created_at": 1763200000, "updated_at": 1763200000,
  "documents": [
    {"id": 1, "registration_id": 1, "doc_type": "business_license",
     "file_path": "uploads/9f2c…e1.pdf", "original_name": "license.pdf",
     "uploaded_at": 1763200100}
  ]
}
```

### Routes

| Route | Behaviour |
| ----- | --------- |
| `POST /api/supplier-registrations` | Creates the draft with the step-1 fields → `201`. If the account already has a dossier the stored one is returned unchanged with `200` (one dossier per user: `user_id` is `UNIQUE`). |
| `GET /api/supplier-registrations/me` | Caller's dossier plus its documents → `200`; `404 {"error":"no supplier registration for this account"}` when the wizard was never started. |
| `GET /api/supplier-registrations/{id}` | One dossier plus its documents; owner only. |
| `PATCH …/{id}/step1` | Business and representative fields (step 1). |
| `PATCH …/{id}/step2` | Licence-owner fields (step 2). The files themselves go through the upload route. |
| `PATCH …/{id}/step3` | Warehouse address and map coordinates (step 3). |
| `POST …/{id}/documents` | One document per call, `multipart/form-data`. |
| `POST …/{id}/submit` | Runs the completeness check and moves the dossier to `submitted`. |

A `PATCH` replaces the whole step, so all of its fields must be sent together.
Edits are only allowed while `status` is `draft`; anything else answers
`409 {"error":"only a draft registration can be edited"}`. Invalid input
answers `400 {"error":"validation failed","fields":{"<field>":"<reason>"}}`.

### Field rules

| Fields | Rule |
| ------ | ---- |
| `legal_name`, `representative_name`, `owner_name` | at least 3 characters |
| `representative_role`, `city`, `warehouse_name` | at least 2 characters |
| `address` | at least 10 characters |
| `business_type`, `activity_field`, `province` | non-empty |
| `national_id` | exactly 11 digits (شناسه ملی کسب‌وکار) |
| `economic_code` | exactly 12 digits |
| `chamber_reg_no` | 4 to 10 digits |
| `representative_mobile` | 11 digits starting with `09` |
| `landline` | 11 digits starting with `0` |
| `owner_national_code` | exactly 10 digits (کد ملی نماینده) |
| `postal_code` | exactly 10 digits |
| `warehouse_lat` / `warehouse_lng` | required, `-90..90` / `-180..180` |

Digit fields accept Persian and Arabic-Indic digits, which are folded to ASCII
before they are stored (`toEnglishDigits` in `lib/format.ts`). Text fields are
trimmed. Lengths are counted in runes, so Persian names count as characters.

### Documents

`POST /api/supplier-registrations/{id}/documents` takes `multipart/form-data`:

| Part | Value |
| ---- | ----- |
| `file` | The file itself. |
| `doc_type` | `business_license` (مجوز رسمی کسب‌وکار) or `national_id_card` (کارت ملی نماینده) — the two slots of step 2, both required. |

| Rule | Behaviour |
| ---- | --------- |
| Accepted types | JPEG, PNG, WebP and PDF — the `accept` list of `DocumentUpload.tsx`. The type is sniffed from the bytes (`http.DetectContentType`), not trusted from the client header. |
| Size | Max **5 MB** per file; larger answers `400 {"error":"file is larger than 5 MB"}`. The wizard's helper text says 10 MB, so the API is the stricter of the two. |
| Wrong type | `400 {"error":"unsupported file type: only JPEG, PNG, WebP and PDF files are accepted"}`. |
| Unknown slot | `400` when `doc_type` is missing or not one of the two values. |
| Storage | A random name under `backend/uploads/` (gitignored, created on start); the row keeps that path in `file_path` and the client name in `original_name`. |
| Re-upload | A second upload for the same `doc_type` replaces the previous row and deletes the old file. |
| Response | `201` with the document object. |

Use `OMDERAH_UPLOAD_DIR` to move the upload directory:

```bash
OMDERAH_UPLOAD_DIR=./tmp/uploads go run .
```

### Submitting

`POST /api/supplier-registrations/{id}/submit` needs every required field of all
three steps **and** both documents. While something is missing it answers
`422` and lists the gaps, in wizard order:

```json
{
  "error": "the registration is incomplete",
  "missing": [
    "step1.national_id",
    "step2.owner_national_code",
    "step3.warehouse_lng",
    "documents.business_license",
    "documents.national_id_card"
  ]
}
```

On success the dossier is reloaded with `status: "submitted"` and
`submitted_at` set (`200`). Submitting twice answers
`409 {"error":"only a draft registration can be submitted"}` — like any other
write on a dossier that is no longer a draft.

## CORS

`http://localhost:3000` (the Next.js dev server) is the only allowed origin, with
`GET`, `POST`, `PATCH` and `OPTIONS` methods and the `Content-Type` plus
`Authorization` request headers. `OPTIONS` preflights are answered with `204`.
Requests from any other origin simply receive no CORS headers.

## Layout

```
backend/
├── main.go              # HTTP server, routing, CORS, auth middleware, JSON helpers
├── api_products.go      # /api/products handlers
├── api_suppliers.go     # /api/suppliers handlers
├── api_auth.go          # /api/auth handlers (OTP issue/verify, me)
├── api_registrations.go # /api/supplier-registrations handlers, upload rules, step validation
├── internal/auth/       # phone normalisation, role check, JWT issue/verify
├── internal/db/db.go    # SQLite connection, schema, migration runner
├── internal/db/*.go     # categories.go / products.go / suppliers.go / auth.go / registrations.go
├── uploads/             # registration documents (gitignored, created on start)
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
