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
and seeds the tables below from the frontend data:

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
| `seller_stats`          | 4    | `app/(dashboard)/seller/dashboard/page.tsx` (the four `StatCard`s)             |
| `seller_chart_points`   | 5    | the same page's `CHART_POINTS`                                                  |
| `seller_funnel`         | 3    | the same page's `FUNNEL`                                                        |
| `supplier_registrations` | 1   | submitted dossier of the seed dev seller (see “Seller dashboard”)               |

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
| `9121111111`| `seller` | Seller side (`seller_id`) of the seeded `negotiations`; `GET /api/seller/negotiations`. Also owns the seeded submitted supplier dossier, so the seller dashboard and `POST /api/seller/products` work right away. |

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
| GET    | `/api/products/facets` | Live province and category counts of the catalogue.        |
| GET    | `/api/products/{id}` | One product; `404` `{"error":"product not found"}` if unknown. |
| GET    | `/api/suppliers`     | Paged supplier list.                                         |
| GET    | `/api/suppliers/{id}`| Supplier **plus its `products`**; `404` if unknown.            |
| GET    | `/api/buy-requests`  | Public, paged list of the published buy requests.            |
| POST   | `/api/buyer/requests` | Publish a buy request (buyer only) → `201`.                 |
| GET    | `/api/buyer/requests` | The caller's own buy requests, paged.                       |
| GET    | `/api/buyer/requests/{id}` | One of the caller's requests (owner only).             |
| GET    | `/api/buyer/orders`  | The caller's orders, `?status=`/`?from=`/`?to=` filters, paged. |
| GET    | `/api/buyer/orders/{id}` | One of the caller's orders (owner only).                |
| POST   | `/api/buyer/orders`  | Place the order of an agreed negotiation (buyer only) → `201`. |
| GET    | `/api/buyer/saved-products` | The caller's bookmarked products, newest first, paged. |
| POST   | `/api/buyer/saved-products` | Bookmark one product → `201`.                        |
| DELETE | `/api/buyer/saved-products/{product_id}` | Remove one bookmark → `204`.             |
| GET    | `/api/buyer/negotiations` | The caller's negotiations, `?tab=`/`?q=` filters, paged. |
| POST   | `/api/buyer/negotiations` | Open a thread from a catalogue product (buyer only) → `201`. |
| GET    | `/api/buyer/negotiations/{id}` | One negotiation with messages, proposals and invoice (owner only). |
| GET    | `/api/buyer/negotiations/{id}/invoice` | The invoice preview object of one negotiation.      |
| POST   | `/api/buyer/negotiations/{id}/messages` | Send a message → `201`.                            |
| POST   | `/api/buyer/negotiations/{id}/proposals` | Send a price proposal → `201`.                    |
| POST   | `/api/buyer/negotiations/{id}/proposals/{proposalId}/accept` | Accept a seller proposal → `200`. |
| GET    | `/api/seller/negotiations` | The same negotiations from the seller side, paged.         |
| POST   | `/api/seller/negotiations/{id}/messages` | Seller reply → `201`.                             |
| POST   | `/api/seller/negotiations/{id}/proposals` | Seller counter-proposal → `201`.                  |
| GET    | `/api/seller/dashboard` | Seeded KPI/chart/funnel blocks plus the caller's live counts (see below). |
| GET    | `/api/seller/orders` | The orders of the caller's legal entity, `?status=`/`?from=`/`?to=` filters, paged. |
| PATCH  | `/api/seller/orders/{id}` | Move one order one delivery stage forward (owner only). |
| GET    | `/api/seller/products` | The products the caller published, paged.                   |
| POST   | `/api/seller/products` | Publish one product for the caller's shop → `201`.         |
| GET    | `/api/seller/report` | The orders of the caller's legal entity as a CSV download (`?format=csv`). |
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
`/api/buyer/orders`, `/api/buyer/saved-products`, `/api/buyer/negotiations`,
`/api/seller/negotiations`, `/api/seller/products` and `/api/seller/orders`
return:

```json
{"items":[ ... ],"total":9,"page":1,"per_page":12,"total_pages":1}
```

`per_page` defaults to **12** and is capped at 100; `page` defaults to 1.

### `GET /api/products` query parameters

| Parameter      | Behaviour                                                                 |
| -------------- | ------------------------------------------------------------------------- |
| `q`            | Substring match on title, supplier name or province (like the frontend's `matchesQuery`). |
| `category`     | Exact match on the title of one `GET /api/categories` row (`کشاورزی و غذایی`); an unknown value is an empty page, not an error. |
| `province`     | Exact province match (`مازندران`).                                          |
| `min_price`    | `price_from >= value`.                                                     |
| `max_price`    | `price_from <= value`.                                                     |
| `min_order`    | Keeps `min_order_value <= value` (in kg); `none` disables the filter.        |
| `ready_to_ship`| `1`/`true` keeps ready-to-ship products only.                               |
| `sort`         | `relevant` (default, catalogue order), `cheapest`, `expensive`, `rating`.    |
| `page`, `per_page` | Pagination.                                                           |

`sort=relevant` is `id ASC`; `cheapest`/`expensive` order by `price_from`;
`rating` orders by `rating_value` descending.

### Categories of the catalogue

`products.category` holds the **title** of one `GET /api/categories` row (not its
slug), so the homepage cards can link straight to
`/search?category=<title>`. The nine seeded products are backfilled with the
best-fitting category of the eight seeded categories:

| Product id | Product | Category |
| ---------- | ------- | -------- |
| 1 | برنج طارم هاشمی درجه یک | کشاورزی و غذایی |
| 2 | برنج صدری دم‌سیاه گیلان | کشاورزی و غذایی |
| 3 | برنج فجر سورت‌شده | کشاورزی و غذایی |
| 4 | برنج شیرودی ممتاز | کشاورزی و غذایی |
| 5 | برنج طارم محلی معطر | کشاورزی و غذایی |
| 6 | برنج نیم‌دانه هاشمی | کشاورزی و غذایی |
| 7 | پسته اکبری صادراتی | کشاورزی و غذایی |
| 8 | لپ‌تاپ لنوو ThinkBook 15 | کالای الکترونیک |
| 9 | گرانول پلی‌اتیلن بادی HDPE | مواد اولیه |

The other five categories of the seed — ماشین‌آلات صنعتی، ساختمان و مصالح،
بسته‌بندی، پوشاک و نساجی، سایر دسته‌ها — hold no seeded product, so they are
listed by `GET /api/categories` but have no facet entry (`count: 0` for the
sidebar). The backfill only writes a row whose `category` is still empty, so a
category changed by hand is never overwritten; `POST /api/seller/products`
stores the `category` a seller sends.

### `GET /api/products/facets`

Live filter counts, computed from the `products` table on every call (empty
values are left out, order is by count descending, then name):

```json
{
  "provinces": [
    {"name": "تهران", "count": 3},
    {"name": "مازندران", "count": 3},
    {"name": "گیلان", "count": 2},
    {"name": "کرمان", "count": 1}
  ],
  "categories": [
    {"name": "کشاورزی و غذایی", "count": 7},
    {"name": "مواد اولیه", "count": 1},
    {"name": "کالای الکترونیک", "count": 1}
  ]
}
```

Each count always equals the `total` of `GET /api/products` with the same
`?province=` / `?category=`, which is what the search sidebar renders instead of
the old hard-coded numbers.

### Saved products

The bookmark button of the product page (`ذخیره`) writes one row of
`saved_products (buyer_id, product_id, saved_at)`, `UNIQUE` per pair:

| Route | Behaviour |
| ----- | --------- |
| `GET /api/buyer/saved-products` | The caller's bookmarks, newest first, in the list envelope; each item is the product row plus `saved_at`. |
| `POST /api/buyer/saved-products` | Body `{"product_id": 7}` → `201` with the saved row. |
| `DELETE /api/buyer/saved-products/{product_id}` | Removes the bookmark → `204` with no body. |

| Case | Answer |
| ---- | ------ |
| Unknown `product_id` | `404 {"error":"product not found"}` |
| Pair already saved | `409 {"error":"the product is already saved"}` |
| Missing or non-positive `product_id` | `400 {"error":"validation failed","fields":{"product_id":"is required"}}` |
| Removing a bookmark that does not exist | `404 {"error":"the product is not saved"}` |
| Seller token | `403 {"error":"only buyer accounts can use the buyer area"}` |

```console
$ curl -X POST http://localhost:8080/api/buyer/saved-products \
    -H "Authorization: Bearer $BUYER_TOKEN" -H 'Content-Type: application/json' \
    -d '{"product_id":7}'
{"id":7,"title":"پسته اکبری صادراتی",…,"category":"کشاورزی و غذایی","saved_at":1794736815}
```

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
| — | `negotiation_id` | `null`-able link to the negotiation the order was placed from; the seeded rows keep `null`, an order created through `POST /api/buyer/orders` carries its thread. |

```json
{
  "id": 1, "order_number": "1405-0842", "buyer_id": 2, "negotiation_id": null,
  "product_id": 1,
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

An order starts at the buyer's side: once a negotiation is `agreed`, the buyer
places the order from that thread and the seller walks it along the four
delivery stages.

| Route | Behaviour |
| ----- | --------- |
| `GET /api/buyer/orders` | The caller's orders, newest first, paged. `?status=` keeps one stage; `?from=`/`?to=` narrow the list to a date range. An unknown status or a malformed date answers `400`. |
| `GET /api/buyer/orders/{id}` | One order; `404` if unknown, `403 {"error":"the order belongs to another account"}` for a foreign id. |
| `POST /api/buyer/orders` | Places the order of one agreed negotiation → `201` with the stored order. |
| `GET /api/seller/orders` | The orders of the caller's legal entity, newest first, paged, same `?status=` and `?from=`/`?to=` filters. |
| `PATCH /api/seller/orders/{id}` | `{"status":"…"}` → `200` with the updated order; only one stage forward is accepted. |

`status` is one of `producing`, `loaded`, `transit`, `delivered` — the
`statusType` values of the dashboard, enforced by a `CHECK` constraint on the
table.

#### Date range (`?from=` / `?to=`)

Both order lists accept the range the dashboard's «۷ روز گذشته» / «۳۰ روز گذشته»
control sends. The bounds are **unix seconds** — the same shape the API returns
for `created_at` — and the interval is **closed**, so an order created exactly on
a bound is kept:

| Parameter | Behaviour |
| --------- | --------- |
| `from` | `created_at >= value`. |
| `to` | `created_at <= value`. |
| neither | Every order of the caller. |
| `from=abc` | `400 {"error":"from must be unix seconds"}` |
| `to=-5` | `400 {"error":"to must be unix seconds"}` |

```console
# the orders of the last seven days (now - 7 * 86400 .. now)
$ curl -H "Authorization: Bearer $BUYER_TOKEN" \
    "http://localhost:8080/api/buyer/orders?from=1794130000&to=1794734800"
{"items":[…],"total":3,"page":1,"per_page":12,"total_pages":1}
```

```console
$ curl -H "Authorization: Bearer $BUYER_TOKEN" \
    "http://localhost:8080/api/buyer/orders?status=delivered"
{"items":[{"id":4,"order_number":"1405-0821",…,"status":"delivered"},
          {"id":5,"order_number":"1405-0815",…,"status":"delivered"}],
 "total":2,"page":1,"per_page":12,"total_pages":1}
```

### Placing an order

`POST /api/buyer/orders` takes one field, the thread the deal was agreed in:

```console
$ curl -X POST http://localhost:8080/api/buyer/orders \
    -H "Authorization: Bearer $BUYER_TOKEN" -H 'Content-Type: application/json' \
    -d '{"negotiation_id":1}'
{"id":6,"order_number":"1405-0843","buyer_id":2,"negotiation_id":1,"product_id":1,
 "product_title":"برنج طارم هاشمی درجه یک","unit_price":126000,…,
 "supplier_name":"شالیکوبی خوشه طلایی","supplier_location":"مازندران · بابل",
 "quantity_label":"۵,۰۰۰ کیلوگرم","total_price":633000000,"status":"producing",…}
```

The server builds the whole row from the thread, so a client can never reprice a
deal:

| Order field | Source |
| ----------- | ------ |
| `order_number` | The next free number of the seed sequence, same shape (`1405-0842` → `1405-0843`); `UNIQUE`, so two orders never share one. |
| `buyer_id` | The caller. |
| `product_id`, `product_title`, `image_url` | The thread's `product_id`, `product_title`, `image_url`. |
| `unit_price` | The thread's `last_offer_price` — the agreed price per kilo, never recomputed. |
| `quantity_label` | The thread's `unit_weight_label`. |
| `total_price` | The thread's `final_amount` (the invoice total). |
| `supplier_name`, `supplier_location` | The thread's `supplier_name`, `location`. |
| `status`, `created_at` | `producing` and the server clock. |

| Case | Answer |
| ---- | ------ |
| Verified body | `201` with the stored order |
| Missing/zero `negotiation_id` | `400 {"error":"validation failed","fields":{"negotiation_id":"is required"}}` |
| Unknown thread | `404 {"error":"negotiation not found"}` |
| Thread of another buyer | `403 {"error":"the negotiation belongs to another account"}` |
| Thread still `negotiating`/`expired` | `409 {"error":"only an agreed negotiation can be ordered"}` |
| Thread already ordered | `409 {"error":"an order already exists for this negotiation"}` |

`negotiation_id` is `UNIQUE` on the table, so a thread can own at most one
order; `GET /api/buyer/negotiations/{id}` carries that order back in `order`
(`null` until it is placed), which is what the chat page reads.

### Seller order routes

Orders keep the supplier name denormalised, so the seller side is matched by
name: `GET /api/seller/orders` returns the rows whose `supplier_name` equals the
`legal_name` of the caller's supplier dossier — the same match as the
dashboard's `total_orders` count. An account without a dossier owns no order and
receives an empty page.

`PATCH /api/seller/orders/{id}` moves one order **one stage forward**:
`producing` → `loaded` → `transit` → `delivered`.

| Target | Answer |
| ------ | ------ |
| The next stage | `200` with the updated order |
| A skipped stage (`producing` → `transit`) | `409 {"error":"an order can only move to the next stage (loaded)"}` |
| The current stage or a backwards move | `409`, same message |
| Any status after `delivered` | `409 {"error":"the order is already delivered"}` |
| Order of another supplier, or caller without a dossier | `403 {"error":"the order belongs to another supplier"}` |
| Unknown id | `404 {"error":"order not found"}` |

```console
$ curl -X PATCH http://localhost:8080/api/seller/orders/6 \
    -H "Authorization: Bearer $SELLER_TOKEN" -H 'Content-Type: application/json' \
    -d '{"status":"loaded"}'
{"id":6,"order_number":"1405-0843",…,"status":"loaded",…}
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
               "status": "negotiating", "status_label": "در حال مذاکره", "issued_at": 1791071400 },
  "order": null
}
```

`GET /api/buyer/negotiations/{id}` returns that object; the list endpoints
return the negotiation fields only (without
`messages`/`proposals`/`invoice`/`order`), inside the usual list envelope.

`order` is the order placed from that thread (see “Order routes”); it stays
`null` until the buyer places one, so the chat page can offer “ثبت سفارش” on an
agreed thread and show the order number and stage afterwards.

### Routes

| Route | Behaviour |
| ----- | --------- |
| `GET /api/buyer/negotiations` | The caller's threads, newest first, paged. `?tab=active` or `?tab=archived` keeps one page tab (any other value → `400 {"error":"tab must be active or archived"}`); `?q=` matches the product title, the supplier name or the code, like the page filter. |
| `POST /api/buyer/negotiations` | Opens a thread from one catalogue product → `201` with the stored thread (see “Opening a thread from a product”). |
| `GET /api/buyer/negotiations/{id}` | One thread with `messages` (oldest first), `proposals` (oldest first), the `invoice` preview and `order` (the order placed from it, `null` until the buyer places one); `404` if unknown, `403 {"error":"the negotiation belongs to another account"}` for a foreign id. |
| `GET /api/buyer/negotiations/{id}/invoice` | The `invoice` object alone. Its fields are exactly the ones `InvoicePreviewModal` reads from `item`; the party blocks, the delivery terms and the payment date of the modal are frontend constants and stay there. |
| `POST /api/buyer/negotiations/{id}/messages` | `{"body":"…"}` → `201` with the stored message. `body` is trimmed and required. |
| `POST /api/buyer/negotiations/{id}/proposals` | `{"price":124000,"quantity_label":"۵,۰۰۰ کیلوگرم"}` → `201` with the proposal, `status: "pending"`; it also sets `last_offer_price` to that price and touches `updated_at`. No total is recomputed. |
| `POST /api/buyer/negotiations/{id}/proposals/{proposalId}/accept` | Accepts one **pending seller** proposal → `200` with the reloaded thread: that proposal becomes `accepted`, every other pending proposal of the thread becomes `rejected`, and the negotiation becomes `status: "agreed"` with the page's agreed label. Money fields stay as stored. |
| `GET /api/seller/negotiations` | The same rows filtered by `seller_id`, same `?tab=`/`?q=`/paging. |
| `GET /api/seller/negotiations/{id}` | One thread of the calling seller with the same detail object as the buyer route (`messages`, `proposals`, `invoice`, `order`); `404` if unknown, `403 {"error":"the negotiation belongs to another account"}` when its `seller_id` is not the caller. The seller chat page (`app/(dashboard)/seller/chat/page.tsx`) reads the history from it. |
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

### Opening a thread from a product

The product page's “گفتگو با تأمین‌کننده” button starts a conversation about the
product it shows, so `POST /api/buyer/negotiations` takes the one field that
product page knows:

```console
$ curl -X POST http://localhost:8080/api/buyer/negotiations \
    -H "Authorization: Bearer $BUYER_TOKEN" -H 'Content-Type: application/json' \
    -d '{"product_id":1}'
{"id":4,"code":"NEGO-1405-04","invoice_code":"INV-1405-8822",
 "category_group":"active","buyer_id":2,"seller_id":3,"product_id":1,
 "product_title":"برنج طارم هاشمی درجه یک",
 "supplier_name":"شالیکوبی خوشه طلایی","rep_name":"",
 "location":"مازندران · بابل","base_price":128000,"last_offer_price":128000,
 "unit_weight_label":"۵۰۰ کیلوگرم","bags_text":"","status":"negotiating",
 "status_label":"در حال مذاکره","discount_percent":"","savings_amount":0,
 "goods_total":0,"shipping_cost":0,"final_amount":0,"image_url":"…",
 "is_archived":false,"created_at":1794736815,"updated_at":1794736815}
```

The server builds the whole row from the product, so a client can only choose
what to talk about:

| Thread field | Source |
| ------------ | ------ |
| `code` | The next free code of the seed sequence (`NEGO-1405-03` → `NEGO-1405-04`); `UNIQUE`, so two threads never share one. |
| `invoice_code` | The next free invoice code of the seed sequence (`INV-1405-8821` → `INV-1405-8822`), the same rule as the order numbers. |
| `buyer_id` | The caller. |
| `seller_id` | The seller account behind `product.supplier_name`. The catalogue stores a supplier as a *name*, so the server resolves it against `supplier_registrations.legal_name` — the same by-name link `POST /api/seller/products` writes when it publishes a product as its seller (`supplier_name = registration.legal_name`) — and keeps the `user_id` of that seller account. A supplier whose legal name matches no seller dossier has nobody to answer, so the request answers `409` instead of opening a dead thread. |
| `product_id`, `product_title`, `image_url` | The product. |
| `supplier_name`, `location` | The product's `supplier_name`, `supplier_location`. |
| `base_price`, `last_offer_price` | **The requested product's** `price_from` — the offer starts at that product's catalogue price. |
| `unit_weight_label` | The product's `min_order_label`. |
| `rep_name`, `bags_text`, `discount_percent` | Empty: a product knows neither the supplier's representative, nor its bagging, nor a discount. |
| `savings_amount`, `goods_total`, `shipping_cost`, `final_amount` | `0` — nothing is negotiated or totalled yet; proposals only move `last_offer_price`, like everywhere else. |
| `status`, `status_label` | `negotiating` and the negotiating label (`در حال مذاکره`). |
| `is_archived`, `created_at`, `updated_at` | `false` and the server clock. |

| Case | Answer |
| ---- | ------ |
| Verified body | `201` with the stored thread |
| Missing/zero `product_id` | `400 {"error":"validation failed","fields":{"product_id":"is required"}}` |
| Unknown product | `404 {"error":"product not found"}` |
| Supplier without a seller account | `409 {"error":"this supplier has no seller account yet"}` — `product_id: 7` (“خشکبار سبز کرمان”) is such a row |
| Seller token | `403 {"error":"only buyer accounts can use the buyer area"}` |

There is **no** equivalent route for a buy request: a buy request carries a
cargo, an amount and a destination but no supplier, so there is nothing to
negotiate with and the API does not invent a counterpart. Buy requests stay
read-only apart from publishing one.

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

## Seller dashboard

The seller dashboard (`app/(dashboard)/seller/dashboard/page.tsx`) mixes two
kinds of data and the backend keeps them apart:

- **Showcase blocks** — the four `StatCard`s, `CHART_POINTS` and `FUNNEL`. Those
  figures come from **Torob traffic and the bot negotiation history** over a
  Jalali window (۱ تا ۱۳ مهر ۱۴۰۵); the page itself warns that every number is a
  sample. The backend can not derive them from `negotiations`, `orders` or
  `products`, so they are **seeded verbatim** from that page and returned
  unchanged — they never move when a negotiation, an order or a product changes.
- **Live counts** — computed from SQLite on every request.

| Table | Columns | Source |
| ----- | ------- | ------ |
| `seller_stats` | `key` (`UNIQUE`), `label`, `value`, `unit`, `delta`, `footnote` | the four `StatCard`s, one row each |
| `seller_chart_points` | `day` (`UNIQUE`), `x`, `mehr_y`, `shahrivar_y`, `mehr_ton`, `shahrivar_ton`, `growth` | `CHART_POINTS` |
| `seller_funnel` | `label` (`UNIQUE`), `value`, `width` | `FUNNEL` |

The values are stored the way the page prints them (`۳٫۸۴`, `۱۲۸,۴۵۰`,
`+۱۶٫۶٪`), Persian digits and separators included; nothing is parsed into a
number on the way in or out. The KPI order is the card order of the page (the
table has no sort column, so the seed insert order is kept), the chart points
run from day ۱ to day ۱۳ (`x` descending) and the funnel from the widest bar
down — the order the page renders.

### `GET /api/seller/dashboard`

Seller only, behind `sellerArea`: no token answers `401`, a buyer token answers
`403 {"error":"only seller accounts can use the seller area"}`. The answer is
the three seeded blocks plus the caller's live counts:

```json
{
  "stats": [
    {"key": "gross_sales", "label": "فروش ناخالص عمده", "value": "۳٫۸۴",
     "unit": "میلیارد تومان", "delta": "۱۶٫۴٪ افزایش",
     "footnote": "پیش از کسر کارمزد و مرجوعی"},
    {"key": "bot_deals", "label": "معاملات نهایی‌شده با ربات", "value": "۴۸",
     "unit": "معامله با ربات هوش مصنوعی", "delta": "۲۳٫۱٪ افزایش",
     "footnote": "از مجموع ۷۲ معامله"},
    {"key": "torob_views", "label": "نمایش کالا در ترب", "value": "۱۲۸,۴۵۰",
     "unit": "نمایش در مقایسه‌گر قیمت", "delta": "۱۲٫۸٪ افزایش",
     "footnote": "۳,۸۲۰ ورود به فروشگاه"},
    {"key": "quote_conversion", "label": "نرخ تبدیل استعلام به معامله", "value": "۸٫۴٪",
     "unit": "از استعلام‌های واجد شرایط", "delta": "۱٫۱ واحد درصد افزایش",
     "footnote": "۷٫۳٪ در بازه مشابه"}
  ],
  "chart": [
    {"day": "۱", "x": 640, "mehr_y": 162, "shahrivar_y": 162, "mehr_ton": "۲٫۱", "shahrivar_ton": "۱٫۸", "growth": "+۱۶٫۶٪"},
    {"day": "۴", "x": 495, "mehr_y": 142, "shahrivar_y": 148, "mehr_ton": "۸٫۴", "shahrivar_ton": "۷٫۲", "growth": "+۱۶٫۷٪"},
    {"day": "۷", "x": 345, "mehr_y": 112, "shahrivar_y": 122, "mehr_ton": "۱۲٫۱", "shahrivar_ton": "۱۰٫۷", "growth": "+۱۳٫۱٪"},
    {"day": "۱۰", "x": 195, "mehr_y": 78, "shahrivar_y": 96, "mehr_ton": "۲۱٫۵", "shahrivar_ton": "۱۸٫۴", "growth": "+۱۶٫۸٪"},
    {"day": "۱۳", "x": 45, "mehr_y": 42, "shahrivar_y": 60, "mehr_ton": "۲۹٫۸", "shahrivar_ton": "۲۵٫۶", "growth": "+۱۶٫۴٪"}
  ],
  "funnel": [
    {"label": "ورود از ترب", "value": "۳,۸۲۰", "width": 100},
    {"label": "استعلام واجد شرایط", "value": "۸۵۶", "width": 62},
    {"label": "معامله نهایی", "value": "۷۲", "width": 24}
  ],
  "open_negotiations": 2,
  "total_products": 0,
  "total_orders": 1
}
```

| Live count | Meaning |
| ---------- | ------- |
| `open_negotiations` | `negotiations` of the caller with `status = "negotiating"` (the seeded seller holds 2: `NEGO-1405-01` and `NEGO-1405-03`). |
| `total_products` | `products` rows whose `created_by` is the caller. |
| `total_orders` | `orders` whose `supplier_name` equals the `legal_name` of the caller's supplier registration; `0` when the account has no dossier. Orders only keep the supplier name, so the match is by name. |

### Seller products

`products` gained a nullable `created_by` column: the nine seeded catalogue rows
keep `NULL`, every product published through the API carries the seller's user
id.

| Route | Behaviour |
| ----- | --------- |
| `GET /api/seller/products` | The caller's products (`created_by` = caller), newest first, paged like the other lists. |
| `POST /api/seller/products` | Publishes one product → `201` with the stored row. |

The publish modal (`افزودن کالای عمده جدید`) only has three inputs — نام کالای
عمده، حداقل سفارش (کیلوگرم)، قیمت پایه هر کیلو (تومان) — so those are the required
fields; the rest of the body is optional:

| Field | Rule |
| ----- | ---- |
| `title` | required (نام کالای عمده) |
| `min_order_value` | required, positive, in kg (حداقل سفارش) |
| `price_from` | required, positive, tomans per kg (قیمت پایه هر کیلو) |
| `unit` | optional, defaults to `تومان / کیلوگرم` |
| `badge`, `image_url` | optional display fields of the catalogue rows |
| `category` | optional; the title of one `GET /api/categories` row, stored as `products.category` so `?category=` finds the row |

The supplier block never comes from the request: `supplier_name` is the
`legal_name` of the caller's dossier, `supplier_location` its `province · city`
and `province` its province. `min_order_label` is built from the min order
(`500` → `۵۰۰ کیلوگرم`), `rating_value` starts at `0` and `ready_to_ship` at
`false`. Publishing needs a dossier in **any** status — a bare draft is enough,
but an account without one answers `422`.

| Case | Answer |
| ---- | ------ |
| Verified body | `201` with the stored product |
| Missing/blank title, non-positive order or price | `400 {"error":"validation failed","fields":{"<field>":"<reason>"}}` |
| Buyer token | `403 {"error":"only seller accounts can use the seller area"}` |
| No supplier dossier | `422 {"error":"complete your supplier registration first"}` |

```console
$ curl -X POST http://localhost:8080/api/seller/products \
    -H "Authorization: Bearer $SELLER_TOKEN" -H 'Content-Type: application/json' \
    -d '{"title":"برنج طارم استخوانی ممتاز","min_order_value":500,"price_from":128000}'
{"id":10,"title":"برنج طارم استخوانی ممتاز","supplier_name":"شالیکوبی خوشه طلایی",
 "supplier_location":"مازندران · بابل","province":"مازندران","min_order_value":500,
 "min_order_label":"۵۰۰ کیلوگرم","price_from":128000,"unit":"تومان / کیلوگرم",
 "badge":"","badge_variant":"","image_url":"","rating_value":0,
 "ready_to_ship":false,"created_by":2}

$ curl -H "Authorization: Bearer $SELLER_TOKEN" \
    http://localhost:8080/api/seller/products
{"items":[{"id":10,"title":"برنج طارم استخوانی ممتاز",…,"created_by":2}],
 "total":1,"page":1,"per_page":12,"total_pages":1}
```

### Seller report (CSV)

`GET /api/seller/report?format=csv` backs the dashboard's «دریافت گزارش» button:
it answers the orders of the caller's legal entity as a downloadable file, with
the same by-name scope as `GET /api/seller/orders` (no paging, newest first).

| Aspect | Value |
| ------ | ----- |
| Headers | `Content-Type: text/csv; charset=utf-8`, `Content-Disposition: attachment; filename="report.csv"` |
| Columns | `order_number, date, product, quantity, unit_price, total_price, status` |
| `date` | The calendar day of `created_at` in UTC (`2026-10-04`) |
| Prices | Plain integers in tomans, so a spreadsheet can sum them |
| `format` | `csv` only; a missing or different value answers `400 {"error":"format must be \"csv\""}` |
| No dossier | `200` with the header row only |
| Buyer token | `403 {"error":"only seller accounts can use the seller area"}` |

```console
$ curl -H "Authorization: Bearer $SELLER_TOKEN" \
    "http://localhost:8080/api/seller/report?format=csv" -OJ
$ cat report.csv
order_number,date,product,quantity,unit_price,total_price,status
1405-0842,2026-10-04,برنج طارم هاشمی درجه یک,۱,۰۰۰ کیلوگرم,130000,130000000,producing
```

### Seeded supplier dossier

The seed seller (`09121111111`) also owns a **submitted** dossier, so the
products flow is testable without walking the wizard: legal name
`شالیکوبی خوشه طلایی`, representative `حسین رضایی` and the location
`مازندران · بابل` come from the seeded negotiation, the remaining required
digit fields are filled with seed values of the right shape (11-digit national
id, 12-digit economic code, 10-digit postal code, …). The seeder only inserts
the dossier when the account has none (`user_id` is `UNIQUE`), so a
hand-edited registration is never overwritten.

### Migration

Two columns were added to existing tables — `products.created_by` and
`orders.negotiation_id` — plus three more from later parts:
`products.category`, `supplier_registrations.tracking_code` and the
`saved_products` table. SQLite has no `ADD COLUMN IF NOT EXISTS`, so on every
start the migration inspects `PRAGMA table_info(…)` and adds the missing column
plus its index when it is absent (`orders.negotiation_id` gets a `UNIQUE` index,
so one thread owns at most one order). Existing rows keep their values and answer
`"created_by": null` / `"negotiation_id": null`; nothing is rewritten or
dropped. `products.category` is then backfilled from the seed mapping (only where
it is still empty) and every dossier that already left `draft` is stamped with
its tracking code. The seller tables and `saved_products` are plain
`CREATE TABLE IF NOT EXISTS` additions.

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
  "tracking_code": "", "submitted_at": null, "created_at": 1763200000,
  "updated_at": 1763200000,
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

On success the dossier is reloaded with `status: "submitted"`,
`submitted_at` set and a `tracking_code` (`200`). Submitting twice answers
`409 {"error":"only a draft registration can be submitted"}` — like any other
write on a dossier that is no longer a draft.

#### Tracking code

The reference is derived from the row id on the server, never from the client:
`"OMD-1405-"` plus the id zero padded to six digits.

| Registration | `tracking_code` |
| ------------ | --------------- |
| 1 | `OMD-1405-000001` |
| 42 | `OMD-1405-000042` |

It is returned by the submit response and by the dossier payload of every read
(`GET /api/supplier-registrations/me` and `/{id}`, which is what the review page
shows), and it stays empty (`""`) while the dossier is still a `draft`.

## CORS

`http://localhost:3000` (the Next.js dev server) is the only allowed origin, with
`GET`, `POST`, `PATCH`, `DELETE` and `OPTIONS` methods and the `Content-Type` plus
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
├── api_orders.go        # /api/buyer/orders and /api/seller/orders handlers, order placement
│                        # from an agreed negotiation, delivery-stage transitions
├── api_negotiations.go  # /api/buyer/negotiations and /api/seller/negotiations handlers,
│                        # sellerArea guard, message/proposal payloads
├── api_registrations.go # /api/supplier-registrations handlers, upload rules, step validation
├── api_seller.go        # /api/seller/dashboard and /api/seller/products handlers
├── internal/auth/       # phone normalisation, role check, JWT issue/verify
├── internal/db/db.go    # SQLite connection, schema, migration runner
├── internal/db/*.go     # categories.go / products.go / suppliers.go / auth.go /
│                        # registrations.go / buy_requests.go / orders.go / negotiations.go /
│                        # seller.go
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
  (`۱۴۰۵-۰۸۴۲` → `1405-0842`) and are `UNIQUE`, so a re-seed never duplicates a
  row. An order created through `POST /api/buyer/orders` continues that sequence
  (`1405-0843`, …) and copies every money and label field of its negotiation, so
  the API never reprices a deal. Buy requests stay read-only for the client apart
  from publishing a request.
- Negotiations are never repriced by the backend: a proposal only moves
  `last_offer_price` to the offered price, and accepting one flips the proposal
  and negotiation statuses, leaving `goods_total`, `shipping_cost`,
  `final_amount` and `savings_amount` exactly as stored.
- The seller dashboard's KPI cards, chart points and funnel steps are demo data
  seeded from `app/(dashboard)/seller/dashboard/page.tsx`. They are not
  aggregates: they describe Torob traffic and the bot negotiation history, which
  the backend can not observe, so they stay fixed. Only `open_negotiations`,
  `total_products` and `total_orders` of that response are computed.
- Products published through `POST /api/seller/products` are linked to their
  seller with `created_by`; the seeded catalogue keeps `created_by: null`, so a
  seller list only ever shows what that account published.
- The seller area's `GET /api/seller/products` list (`created_by`) and the
  dashboard's `total_orders` count (supplier name match) come from different
  keys, because orders never store a seller id.
