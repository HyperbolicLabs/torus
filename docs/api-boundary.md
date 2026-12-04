# torus-server: public vs private boundary (v1)

One binary, two listeners.

| Listener | Flag (env) | Default | Package |
|---|---|---|---|
| public | `--public-addr` (`TORUS_PUBLIC_ADDR`) | `:8080` | `internal/server/public` |
| admin | `--admin-addr` (`TORUS_ADMIN_ADDR`) | `127.0.0.1:9090` | `internal/server/admin` |

The server refuses to start if the admin address isn't loopback and
`--admin-token` (`TORUS_ADMIN_TOKEN`) is unset; with a token set, admin
requests need `Authorization: Bearer <token>`. `internal/server/httpx` holds
shared helpers; its request log records only method, route pattern, status,
duration and a request ID. A test asserts that the public mux serves no
`/admin` routes and that `public` doesn't import `admin`.

## Storage

- `submissions`: public columns only, plus `status` (`listed | unranked |
  quarantined | hidden`), `notes` (public reasons a result is unranked) and
  `payload_digest` (sha256 of the stored document, UNIQUE). The stored
  document is the submission re-encoded with the schema's fields only,
  then sanitized (non-`NCCL_` variables dropped, unpublishable values
  redacted, digests re-keyed), so bodies that publish the same document
  are the same submission. The digest is pinned for the golden payload
  (`TestStoredDigestPinned`): a change to what is stored changes it. A repeat returns 200 with the same id and status and **no**
  manage token: the token issued first is never replaced, so a copy of a
  document grants no control over it. Ids are 128 random bits, base32
  (26 chars), unrelated to the payload digest.
- `submission_private`: `manage_token_hash`, `check_failures`,
  `private_digests`. Only the admin listener reads it; the public listener
  gets a `store.Public`, which has no method that returns private columns.
- `tombstones(id, deleted_at, actor, reason, payload_digest)`; a GET of a
  deleted id is 410, and so is a POST of a deleted document.
- `admin_actions(id, at, actor, action, submission_id, reason)`, append-only.

## Keys

- `k = HMAC(root_pepper, client_digest)`, kept only in
  `submission_private.private_digests` (public id → k).
- public id = `kind_` + base32(HMAC(display_key, k))[:26], with
  `display_key = HMAC(root_pepper, "display/v1")`. Rotating the display key
  re-derives public ids from k. Raw client digests are never stored.

## Abuse controls

Abuse controls (rate limits, reputation) belong to the deployment, not this
server: put them at your edge/proxy. Operators build moderation tooling on
the admin API. The server stores no data derived from client IP addresses.

## Public API

- `POST /v1/submissions` → 201; 200 for a document already stored (no
  manage token); 410 for a deleted one; 413 over 8 MiB decoded (gzip is
  accepted); 415 for another Content-Encoding; 503 with `Retry-After` when
  the replica's submission byte budget is in use
  `{id, url, status, manageToken}`. `manageToken` (`tmt_` + base64url of 32
  random bytes) is shown once; only its sha256 is kept.
- `DELETE /v1/submissions/{id}` with `Authorization: Bearer tmt_…` → 204;
  the row goes and a tombstone stays.
- `GET /v1/results`, `/v1/results/{id}`, `/v1/results/{id}/raw`, `/v1/skus`,
  `/r/{id}`, `/`, `/install.sh`. Responses are explicit types (`ResultCard`,
  `ResultDetail`), never stored rows; `/raw` is the stored redacted,
  re-keyed document.
- `GET /compare?id=A&id=B…[&op=]`: two to four results side by side against
  the first, read from the same stored results; unknown or deleted ids are
  named and skipped. Cached publicly only when every result is listed.
- Validation the server does itself: labels match `^[A-Za-z0-9._-]{1,63}$`,
  max 8, and no key names a provider or region (reserved until submissions
  are authenticated), else 422. NCCL variables are published as set,
  except values that may identify a machine or network: names containing
  `IFNAME`, `ADDR`, `HOST`, `COMM_ID`, `FILE` or `PATH`, and values holding
  a `/`, an IPv4 address or more than 256 characters, are stored as
  `<redacted>`.
- Caching: listed results, lists and `/` get `public, max-age=60,
  stale-while-revalidate=300`. Non-listed results get `no-store`,
  `X-Robots-Tag: noindex`, `Referrer-Policy: no-referrer`. `GET /v1/*` sends
  `Access-Control-Allow-Origin: *`; POST and DELETE send no CORS headers.

## Admin API (loopback)

Every request needs `X-Torus-Operator: <name>`; mutations need a `reason` and
are written to `admin_actions`.

- `GET /admin/v1/submissions?status=&limit=` and `GET /admin/v1/submissions/{id}`
  (public columns plus the private projection; never the manage token hash)
- `POST /admin/v1/submissions/{id}/status {status, reason}`
- `DELETE /admin/v1/submissions/{id} {reason}`

## Deferred (TODO)

- separate Postgres roles per listener; oauth2-proxy in front of admin
- generating handlers from `api/openapi.yaml` (oapi-codegen); they are hand-written today
- `held` state and the 72h hold for anonymous results
- accounts, enrolled keys, signed payloads
