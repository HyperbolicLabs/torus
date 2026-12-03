# torus-server: public vs private boundary (v1)

One binary, two listeners.

| Listener | Flag (env) | Default | Package |
|---|---|---|---|
| public | `--public-addr` (`TORUS_PUBLIC_ADDR`) | `:8080` | `internal/server/public` |
| admin | `--admin-addr` (`TORUS_ADMIN_ADDR`) | `127.0.0.1:9090` | `internal/server/admin` |

The server refuses to start if the admin address isn't loopback and
`--admin-token` (`TORUS_ADMIN_TOKEN`) is unset; with a token set, admin
requests need `Authorization: Bearer <token>`. `internal/server/httpx` holds
the shared bits (request log, body limit, client IP). A test asserts that the
public mux serves no `/admin` routes and that `public` doesn't import `admin`.

## Storage

- `submissions`: public columns only, plus `status` (`listed | quarantined |
  hidden`) and `payload_digest` (sha256 of the received body, UNIQUE). An
  identical re-POST returns the same id with a fresh manage token. Ids are
  128 random bits, base32 (26 chars), unrelated to the payload digest.
- `submission_private`: `ip_prefix_hash`, `manage_token_hash`, `user_agent`,
  `check_failures`, `private_digests`, `expires_at`. Only the admin listener
  reads it. The public listener gets a `store.Public`, which has no method
  that returns private columns.
- `tombstones(id, deleted_at, actor, reason)`; a GET of a deleted id is 410.
- `admin_actions(id, at, actor, action, submission_id, reason)`, append-only.

## Keys

- `k = HMAC(root_pepper, client_digest)`, kept only in
  `submission_private.private_digests` (public id → k).
- public id = `kind_` + base32(HMAC(display_key, k))[:26], with
  `display_key = HMAC(root_pepper, "display/v1")`. Rotating the display key
  re-derives public ids from k. Raw client digests are never stored.
- client IP: never stored. `ip_prefix_hash = HMAC(ip_key, /24 or /48)`, with
  `ip_key = HMAC(root_pepper, "ip/v1")`. `CF-Connecting-IP` and
  `X-Forwarded-For` count only when the peer is in `--trusted-proxies`
  (`TORUS_TRUSTED_PROXIES`, default none).

## Public API

- `POST /v1/submissions` → 201 (200 on an identical re-POST)
  `{id, url, status, manageToken}`. `manageToken` (`tmt_` + base64url of 32
  random bytes) is shown once; only its sha256 is kept.
- `DELETE /v1/submissions/{id}` with `Authorization: Bearer tmt_…` → 204;
  the row goes and a tombstone stays.
- `GET /v1/results`, `/v1/results/{id}`, `/v1/results/{id}/raw`, `/v1/skus`,
  `/r/{id}`, `/`, `/install.sh`. Responses are explicit types (`ResultCard`,
  `ResultDetail`), never stored rows; `/raw` is the stored redacted,
  re-keyed document.
- Validation the server does itself: labels match `^[A-Za-z0-9._-]{1,63}$`,
  max 8, else 422. NCCL variables outside the allowlist (`NCCL_ALGO`,
  `NCCL_PROTO`, `NCCL_IB_*`, `NCCL_NET_GDR_*`, `NCCL_P2P_*`, `NCCL_NVLS_ENABLE`,
  `NCCL_CROSS_NIC`, `NCCL_{MIN,MAX}_NCHANNELS`, `NCCL_BUFFSIZE`,
  `NCCL_NTHREADS`, `NCCL_COLLNET_ENABLE`), and any name containing `IFNAME`,
  `ADDR` or `HOST`, are stored as `<redacted>`.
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

- separate Postgres roles for the public and admin listeners
- OpenAPI spec and oapi-codegen
- `held` state and the 72h hold for anonymous results
- proof-of-work on submit
- accounts, enrolled keys, signed payloads
- oauth2-proxy in front of the admin listener
- purging `submission_private` rows past `expires_at`
