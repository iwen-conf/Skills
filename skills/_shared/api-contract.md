# Unified HTTP, JSON, Webhook & Upload API Contract

Single source of truth for designing, freezing (`docs/02-API记录/`, `openapi.yaml`, `*.proto`), implementing, and auditing HTTP/RPC APIs.

## 1. HTTP Semantics, Status Boundaries & Server Authority

- **Method & Status Separation**: `GET` read-only/idempotent; `POST` create/action; `PUT`/`PATCH` update; `DELETE` idempotent delete. Distinguish `400/422` schema/validation errors, `401` unauthenticated, `403` forbidden (role/tenant/ownership), `404` single-resource missing, `409` state/idempotency/unique conflict, `429` rate limit, and `5xx` server fault.
- **Empty Collections Are Success**: List/search endpoints with zero matches return `200 OK` with `[]` (never `null` or `404`); include pagination metadata only on paginated routes.
- **Server-Side Authority**: Validate identity, RBAC/ABAC, and object ownership on every entry point; recompute prices, discounts, totals, and quotas server-side (never trust client-supplied prices, roles, states, or raw SQL/sort fragments).

## 2. JSON Wire Schema, Units & Precision

- **Naming & Envelope**: Use one consistent casing project-wide (`snake_case` or `camelCase`, never mixed) and one error-envelope shape boundary-wide (`code` type never drifts between `int` and `string`).
- **Missing vs `null` vs Empty**: Define explicitly per field whether omitted, `null`, and `""`/`[]`/`{}` are distinct (especially on `PATCH` partial updates).
- **Units, Bounds & Precision**: State explicit max byte/UTF-8 character lengths, array/batch size caps, and nesting depth, naming the enforcing layer (gateway / decoder / handler / DB). Format timestamps in **RFC 3339 UTC**; encode money in **integer minor units** or exact decimal strings (never float); serialize `int64` IDs exceeding JS IEEE-754 safe range (`2^53 - 1`) as strings. Specify unknown-key policy (reject vs ignore) and reject duplicate keys.

## 3. Pagination, Idempotency, Webhooks & Async Jobs

- **Single Pagination Contract**: Standardize on cursor (`next_cursor`, `has_more`, `limit`) or offset (`page`, `page_size`, `total`) project-wide with a hard server-side `max_page_size` cap.
- **Idempotency & Concurrency**: State-mutating retries (`POST`/`PATCH` on payments, orders, exports, jobs) require `Idempotency-Key` (same key + same payload -> deterministic replay; same key + mutated payload -> `409`/`422` conflict) or optimistic version CAS (`WHERE status = ?` / `version = ?`).
- **Webhooks & Long-Running Jobs**: Verify incoming/outgoing webhooks over raw bytes using HMAC signatures + bounded timestamp replay windows (`<= 5m`) + deduplicated event IDs; accept async jobs with `202 Accepted` returning a pollable job resource/ID (`GET /jobs/{id}`) rather than holding long HTTP connections.

## 4. File Uploads

- Declare transport (`multipart/form-data`, presigned direct upload, or chunked), max file count, and per-file/total byte caps.
- Sniff magic bytes server-side (never trust filename extensions or client `Content-Type`), sanitize/randomize storage keys (ban path traversal), bound image/archive decode dimensions (anti-zip/pixel-bomb), enforce atomic finalize/commit, and clean up orphaned uploads on abort or timeout.
