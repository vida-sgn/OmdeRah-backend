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
and seeds eight tables from the frontend data:

| Table                   | Rows | Source                                                                        |
| ----------------------- | ---- | ----------------------------------------------------------------------------- |
| `categories`            | 8    | `app/(main)/page.tsx`                                                          |
| `products`              | 9    | `components/search/SearchResults.tsx` (ids 1-6) + `app/(main)/page.tsx` (ids 7-9) |
| `suppliers`             | 3    | `app/(main)/page.tsx`                                                          |
| `buy_requests`          | 3    | `app/(main)/page.tsx` (`BUY_REQUESTS`)                                         |
| `orders`                | 5    | `app/(dashboard)/buyer/dashboard/page.tsx` (`ORDERS`)                          |
| `negotiations`          | 3    | `app/(dashboard)/buyer/negotiations/page.tsx` (`NEGOTIATIONS`)                 |
| `negotiation_messages`  | 5    | `app/(main)/chat/page.tsx` (first thread) + one opening message per thread      |
| `negotiation_proposals` | 3    | one price proposal per thread (`components/chat/ProposalCard.tsx` example)      |

Every seeder uses `INSERT … ON CONFLICT DO NOTHING`, so later starts are
no-ops — existing rows (including hand-edited ones) are left untouched. Apart
from the seed accounts below, the `users` and `otp_codes` tables start empty;
rows appear as people log in.

The seeded buy requests, orders and negotiations belong to a **seed dev buyer**
and the negotiations' seller side to a **seed dev seller**, both created by the
seeder when they are missing:

| Phone       | Role     | Purpose                                                                                  |
| ----------- | -------- | ---------------------------------------------------------------------------------------- |
| `9120000000`| `buyer`  | Owner of the seeded `buy_requests`, `orders` and `negotiations` rows.                     |
| `9121111111`| `seller` | Seller side (`seller_id`) of the seeded `negotiations`; `GET /api/seller/negotiations`.    |

Log in with `09120000000` (the code still comes back as `dev_code`) and the
buyer endpoints return those rows; every other account starts with an empty
dashboard. The seller rows are reached the same way with `09121111111`. Both
seed accounts are only created, never updated: an account that already uses
that phone keeps its stored role.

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
| GET    | `/api/buy-requests`  | Public, paged list of the published buy requests.            |
| POST   | `/api/buyer/requests` | Publish a buy request (buyer only) → `201`.                 |
| GET    | `/api/buyer/requests` | The caller's own buy requests, paged.                       |
| GET    | `/api/buyer/requests/{id}` | One of the caller's requests (owner only).             |
| GET    | `/api/buyer/orders`  | The caller's orders, optional `?status=` filter, paged.      |
| GET    | `/api/buyer/orders/{id}` | One of the caller's orders (owner only).                |
| GET    | `/api/buyer/negotiations` | The caller's negotiations, `?tab=`/`?q=` filters, paged. |
| GET    | `/api/buyer/negotiations/{id}` | One negotiation with messages, proposals and invoice (owner only). |
| GET    | `/api/buyer/negotiations/{id}/invoice` | The invoice preview object of one negotiation.      |
| POST   | `/api/buyer/negotiations/{id}/messages` | Send a message → `201`.                            |
| POST   | `/api/buyer/negotiations/{id}/proposals` | Send a price proposal → `201`.                    |
| POST   | `/api/buyer/negotiations/{id}/proposals/{proposalId}/accept` | Accept a seller proposal → `200`. |
| GET    | `/api/seller/negotiations` | The same negotiations from the seller side, paged.         |
| POST   | `/api/seller/negotiations/{id}/messages` | Seller reply → `201`.                             |
| POST   | `/api/seller/negotiations/{id}/proposals` | Seller counter-proposal → `201`.                  |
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

`/api/products`, `/api/suppliers`, `/api/buy-requests`, `/api/buyer/requests`,
`/api/buyer/orders`, `/api/buyer/negotiations` and `/api/seller/negotiations`
return:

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

## Buy requests and orders

The home page's buy-request cards (`BUY_REQUESTS` in `app/(main)/page.tsx`) and
the buyer dashboard's order table (`ORDERS` in
`app/(dashboard)/buyer/dashboard/page.tsx`) are mirrored by two tables. The
field names come from those two arrays; nothing is added:

| Frontend (`BuyRequest` / `OrderItem`) | API / column | Note |
| ------------------------------------- | ------------ | ---- |
| `title`, `category`, `city` | `title`, `category`, `city` | Verbatim. |
| `amount` | `amount_label` | The label as written (`۵ تن`, `۱۰,۰۰۰ عدد`). |
| `status`, `isUrgent` | `status`, `is_urgent` | `status` is the Persian badge label; `is_urgent` is the flag behind it. |
| `offers` (`۱۲ پیشنهاد`) | `offers_count` (`12`) | Number only; a new request starts at `0`. |
| `time` (`۳۰ دقیقه پیش`) | `created_at` | Relative label → unix seconds. |
| `id` (`۱۴۰۵-۰۸۴۲`) | `order_number` (`1405-0842`) | Persian digits folded to ASCII, unique. |
| `productTitle`, `image`, `supplierName`, `supplierLocation` | `product_title`, `image_url`, `supplier_name`, `supplier_location` | Verbatim. |
| `quantity` | `quantity_label` (`۱,۰۰۰ کیلوگرم`) | Label, not a number. |
| `unitPrice`, `totalPrice` | `unit_price`, `total_price` | Integer tomans (`130000`, `130000000`); the dashboard's "هر کیلو … تومان" prefix and its Persian digits are presentation. |
| `statusType`, `statusLabel` | `status` | The four ASCII stages are stored, the Persian label is the frontend's own mapping (`STATUS_BADGES`). |
| — | `product_id` | `null`-able link to the seeded `products` row of that title. |

```json
{
  "id": 1, "order_number": "1405-0842", "buyer_id": 2, "product_id": 1,
  "product_title": "برنج طارم هاشمی درجه یک", "unit_price": 130000,
  "image_url": "https://images.unsplash.com/…",
  "supplier_name": "شالیکوبی خوشه طلایی", "supplier_location": "مازندران · بابل",
  "quantity_label": "۱,۰۰۰ کیلوگرم", "total_price": 130000000,
  "status": "producing", "created_at": 1791072000
}
```

### Buy request routes

| Route | Behaviour |
| ----- | --------- |
| `GET /api/buy-requests` | Public — no token, like the product list. Paged, newest first. |
| `POST /api/buyer/requests` | Publishes a request for the caller → `201` with the stored row. |
| `GET /api/buyer/requests` | The caller's own requests, paged. |
| `GET /api/buyer/requests/{id}` | One request; `404` if unknown, `403 {"error":"the buy request belongs to another account"}` for a foreign id. |

The dashboard's publish card only has one text input (`#quick-request`, placeholder
"کالا، مقدار و مقصد را بنویسید…"), so `POST` splits that thought into the fields
the home page's `BUY_REQUESTS` rows already carry: `title` (cargo and
conditions), `amount_label` (مقدار) and `city` (مقصد) — all three required — plus
the optional `category` (stored as `""` when omitted, the home page rows put
their own "… · خریدار تأییدشده" label there) and `is_urgent`. `status` is derived
server-side (`is_urgent` → `خرید فوری`, otherwise `در حال دریافت پیشنهاد`, the two
labels of the frontend array) and `offers_count` always starts at `0`, so neither
is accepted from a client. A missing required field answers
`400 {"error":"validation failed","fields":{"<field>":"is required"}}`, like
the wizard.

```console
$ curl -X POST http://localhost:8080/api/buyer/requests \
    -H "Authorization: Bearer $BUYER_TOKEN" -H 'Content-Type: application/json' \
    -d '{"title":"خرید ۱,۰۰۰ کیلوگرم برنج طارم هاشمی · تحویل در تهران","category":"کشاورزی و غذایی · خریدار تأییدشده","amount_label":"۱,۰۰۰ کیلوگرم","city":"تهران","is_urgent":true}'
{"id":4,"buyer_id":2,"title":"خرید ۱,۰۰۰ کیلوگرم برنج طارم هاشمی · تحویل در تهران",…,"status":"خرید فوری","is_urgent":true,"offers_count":0,"created_at":1794736815}
```

### Order routes

Orders are **read-only** in this step: there is no status-transition endpoint
and no order creation route (the dashboard only ever displays them).

| Route | Behaviour |
| ----- | --------- |
| `GET /api/buyer/orders` | The caller's orders, newest first, paged. `?status=` keeps one stage; an unknown value answers `400`. |
| `GET /api/buyer/orders/{id}` | One order; `404` if unknown, `403 {"error":"the order belongs to another account"}` for a foreign id. |

`status` is one of `producing`, `loaded`, `transit`, `delivered` — the
`statusType` values of the dashboard, enforced by a `CHECK` constraint on the
table.

```console
$ curl -H "Authorization: Bearer $BUYER_TOKEN" \
    "http://localhost:8080/api/buyer/orders?status=delivered"
{"items":[{"id":4,"order_number":"1405-0821",…,"status":"delivered"},
          {"id":5,"order_number":"1405-0815",…,"status":"delivered"}],
 "total":2,"page":1,"per_page":12,"total_pages":1}
```

Every `/api/buyer/*` route sits behind `authRequired` **and** the `buyer` role:
no token answers `401 {"error":"missing bearer token"}`, a seller token answers
`403 {"error":"only buyer accounts can use the buyer area"}`, and a record of
another buyer answers `403` as described above.

## Negotiations

The negotiations page (`app/(dashboard)/buyer/negotiations/page.tsx`), the chat
page (`app/(main)/chat/page.tsx` — that is where the chat itself lives; the
negotiations page only links to it with "ادامه گفتگو") and the invoice preview
(`components/InvoicePreviewModal.tsx`) are mirrored by three tables. The seller
dashboard's bot-negotiation table (`app/(dashboard)/seller/dashboard/page.tsx`,
`BotNegotiationRow`) is a read-only summary of the **same** rows:
`GET /api/seller/negotiations` returns them from the seller side, there is no
separate bot system.

| Frontend (`NegotiationItem`) | API / column | Note |
| ---------------------------- | ------------ | ---- |
| `title` | `product_title` | Same naming as the orders. |
| `supplier` | `supplier_name` | Verbatim. |
| `repName`, `location` | `rep_name`, `location` | Verbatim (`مازندران · بابل`). |
| `basePrice` | `base_price` | Integer tomans per kilo (`۱۳۰,۰۰۰` → `130000`); the Persian digits and the "تومان/کیلو" suffix are presentation. |
| `lastOffer` | `last_offer_price` | Same; a new proposal moves it. |
| `unitWeight`, `bagsText` | `unit_weight_label`, `bags_text` | Labels as written (`۵,۰۰۰ کیلوگرم`, `۵۰۰ کیسه ۱۰ کیلوگرمی`). |
| `statusType` | `status` | `negotiating`, `agreed` or `expired` — the three values of the type. |
| `statusLabel` | `status_label` | The badge text the page prints (`در حال مذاکره`, `در انتظار پاسخ فروشنده`, `توافق‌شده · آماده پیش‌فاکتور`). |
| `discountPercent` | `discount_percent` | Stored as text so `۲.۳٪` survives verbatim. |
| `savingsAmount`, `goodsTotal`, `shippingCost`, `finalAmount` | `savings_amount`, `goods_total`, `shipping_cost`, `final_amount` | Integer tomans, as stored. |
| `image` | `image_url` | Verbatim. |
| `categoryGroup` | `category_group` | Derived from `is_archived` (`active` / `archived`), the two tabs of the page. |
| `timeText` | `created_at` | Relative label → unix seconds; `updated_at` moves with every write. |
| `id`, `code`, `invoiceCode` | `id`, `code`, `invoice_code` | `code` is `UNIQUE` (`NEGO-1405-01`). |

Messages follow `MessageBubble` (`from`/`author`/`time` → `sender_role`,
`sender_name`, `created_at`) and proposals follow `ProposalCard`
(`unitPrice`/`volume` → `price`, `quantity_label`; `accepted` → `status`):

```json
{
  "id": 1, "code": "NEGO-1405-01", "invoice_code": "INV-1405-8821",
  "category_group": "active", "buyer_id": 2, "seller_id": 3, "product_id": 1,
  "product_title": "برنج طارم هاشمی درجه یک", "supplier_name": "شالیکوبی خوشه طلایی",
  "rep_name": "حسین رضایی", "location": "مازندران · بابل",
  "base_price": 130000, "last_offer_price": 126000,
  "unit_weight_label": "۵,۰۰۰ کیلوگرم", "bags_text": "۵۰۰ کیسه ۱۰ کیلوگرمی",
  "status": "negotiating", "status_label": "در حال مذاکره",
  "discount_percent": "۳٪", "savings_amount": 20000000,
  "goods_total": 630000000, "shipping_cost": 3000000, "final_amount": 633000000,
  "image_url": "https://images.unsplash.com/…", "is_archived": false,
  "created_at": 1791071400, "updated_at": 1791071460,
  "messages": [
    {"id": 1, "negotiation_id": 1, "sender_role": "buyer", "sender_name": "خریدار",
     "body": "برای ۵ تن برنج، قیمت هر کیلو ۱۲۶,۰۰۰ تومان و تحویل تهران در ۲ روز امکان دارد؟",
     "created_at": 1791071400}
  ],
  "proposals": [
    {"id": 1, "negotiation_id": 1, "offered_by": "seller", "price": 126000,
     "quantity_label": "۵,۰۰۰ کیلوگرم", "status": "pending", "created_at": 1791071460}
  ],
  "invoice": { "negotiation_id": 1, "invoice_code": "INV-1405-8821", "code": "NEGO-1405-01",
               "title": "…", "supplier": "…", "rep_name": "…", "location": "…",
               "unit_weight": "۵,۰۰۰ کیلوگرم", "bags_text": "…", "last_offer": 126000,
               "base_price": 130000, "discount_percent": "۳٪", "savings_amount": 20000000,
               "goods_total": 630000000, "shipping_cost": 3000000, "final_amount": 633000000,
               "status": "negotiating", "status_label": "در حال مذاکره", "issued_at": 1791071400 }
}
```

`GET /api/buyer/negotiations/{id}` returns that object; the list endpoints
return the negotiation fields only (without `messages`/`proposals`/`invoice`),
inside the usual list envelope.

### Routes

| Route | Behaviour |
| ----- | --------- |
| `GET /api/buyer/negotiations` | The caller's threads, newest first, paged. `?tab=active` or `?tab=archived` keeps one page tab (any other value → `400 {"error":"tab must be active or archived"}`); `?q=` matches the product title, the supplier name or the code, like the page filter. |
| `GET /api/buyer/negotiations/{id}` | One thread with `messages` (oldest first), `proposals` (oldest first) and the `invoice` preview; `404` if unknown, `403 {"error":"the negotiation belongs to another account"}` for a foreign id. |
| `GET /api/buyer/negotiations/{id}/invoice` | The `invoice` object alone. Its fields are exactly the ones `InvoicePreviewModal` reads from `item`; the party blocks, the delivery terms and the payment date of the modal are frontend constants and stay there. |
| `POST /api/buyer/negotiations/{id}/messages` | `{"body":"…"}` → `201` with the stored message. `body` is trimmed and required. |
| `POST /api/buyer/negotiations/{id}/proposals` | `{"price":124000,"quantity_label":"۵,۰۰۰ کیلوگرم"}` → `201` with the proposal, `status: "pending"`; it also sets `last_offer_price` to that price and touches `updated_at`. No total is recomputed. |
| `POST /api/buyer/negotiations/{id}/proposals/{proposalId}/accept` | Accepts one **pending seller** proposal → `200` with the reloaded thread: that proposal becomes `accepted`, every other pending proposal of the thread becomes `rejected`, and the negotiation becomes `status: "agreed"` with the page's agreed label. Money fields stay as stored. |
| `GET /api/seller/negotiations` | The same rows filtered by `seller_id`, same `?tab=`/`?q=`/paging. |
| `POST /api/seller/negotiations/{id}/messages` | Seller reply → `201`; the bubble is labelled `rep_name · supplier_name`, the author line of the chat page. |
| `POST /api/seller/negotiations/{id}/proposals` | Seller offer or counter-offer → `201`, `offered_by: "seller"`, same `last_offer_price` update. |

Accepts report their own conflicts:

| Case | Answer |
| ---- | ------ |
| Proposal of another thread or unknown id | `404 {"error":"proposal not found"}` |
| Proposal already `accepted`/`rejected` | `409 {"error":"only a pending proposal can be accepted"}` |
| Proposal offered by the buyer itself | `409 {"error":"only a seller proposal can be accepted"}` |

A message posted through the API is labelled `خریدار` on the buyer side (the
accounts only carry a phone; the buyer dashboard prints its own bubbles as
"شما") and `rep_name · supplier_name` on the seller side, which is the author
line of the chat example.

### Seed data

The three rows of `NEGOTIATIONS`, all on the `active` tab (so `?tab=archived`
is empty), with the seeded buyer as `buyer_id` and the seeded seller as
`seller_id`. The first thread carries the chat example of
`app/(main)/chat/page.tsx` — the buyer's question, the seller's answer and its
`۱۲۶,۰۰۰` proposal — the second is the agreed one (`توافق‌شده · آماده پیش‌فاکتور`,
its proposal is already `accepted`), the third opens with the buyer's `۹۵,۰۰۰`
offer and waits for the seller. Proposals repeat the stored
`last_offer_price`; the seed never invents a different price.

```console
$ curl -H "Authorization: Bearer $BUYER_TOKEN" \
    "http://localhost:8080/api/buyer/negotiations?tab=active"
{"items":[{"id":1,"code":"NEGO-1405-01",…,"status":"negotiating"}, …],
 "total":3,"page":1,"per_page":12,"total_pages":1}

$ curl -H "Authorization: Bearer $BUYER_TOKEN" \
    "http://localhost:8080/api/buyer/negotiations?q=پسته"
{"items":[{"id":2,"code":"NEGO-1405-02",…,"status":"agreed"}],
 "total":1,"page":1,"per_page":12,"total_pages":1}
```

Both areas share the guard rules of the rest of the dashboard: no token →
`401`, a buyer token on `/api/seller/*` →
`403 {"error":"only seller accounts can use the seller area"}`, a seller token on
`/api/buyer/*` → `403 {"error":"only buyer accounts can use the buyer area"}`.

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
| Size | Max **10 MB** per file — the "حداکثر ۱۰ مگابایت" helper text of `DocumentUpload.tsx`; larger answers `400 {"error":"file is larger than 10 MB"}`. |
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
├── api_buy_requests.go  # /api/buy-requests and /api/buyer/requests handlers, buyerOnly guard
├── api_orders.go        # /api/buyer/orders handlers
├── api_negotiations.go  # /api/buyer/negotiations and /api/seller/negotiations handlers,
│                        # sellerArea guard, message/proposal payloads
├── api_registrations.go # /api/supplier-registrations handlers, upload rules, step validation
├── internal/auth/       # phone normalisation, role check, JWT issue/verify
├── internal/db/db.go    # SQLite connection, schema, migration runner
├── internal/db/*.go     # categories.go / products.go / suppliers.go / auth.go /
│                        # registrations.go / buy_requests.go / orders.go / negotiations.go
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
- Order numbers are the dashboard ids with Persian digits folded to ASCII
  (`۱۴۰۵-۰۸۴۲` → `1405-0842`); they are `UNIQUE`, so a re-seed never duplicates a
  row. Buy requests and orders are read-only for the client apart from publishing
  a request: there is no status-transition endpoint yet.
- Negotiations are never repriced by the backend: a proposal only moves
  `last_offer_price` to the offered price, and accepting one flips the proposal
  and negotiation statuses, leaving `goods_total`, `shipping_cost`,
  `final_amount` and `savings_amount` exactly as stored.
