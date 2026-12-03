-- Public data only. Everything in this table may appear on the public API
-- (status permitting), except payload_digest, which is used for dedupe.
-- payload keeps the full redacted, re-keyed document so richer tables
-- (hosts, components, runs, rows) can be backfilled later.
CREATE TABLE submissions (
    id                    text PRIMARY KEY,
    payload_digest        text NOT NULL UNIQUE, -- sha256 of the received body
    received_at           timestamptz NOT NULL DEFAULT now(),
    status                text NOT NULL CHECK (status IN ('listed', 'quarantined', 'hidden')),
    sku                   text NOT NULL,
    gpus_per_node         int NOT NULL,
    nodes                 int NOT NULL,
    host_digest           text NOT NULL,
    fabric_digest         text,
    nccl_version          text NOT NULL DEFAULT '',
    driver                text NOT NULL DEFAULT '',
    cpu_model             text,
    memory_bytes          bigint,
    all_reduce_peak_busbw double precision,
    payload               jsonb NOT NULL
);

CREATE INDEX submissions_sku_received_at ON submissions (sku, received_at DESC);
CREATE INDEX submissions_listed_received_at ON submissions (received_at DESC) WHERE status = 'listed';

-- Operator-only data. Never read by the public listener.
CREATE TABLE submission_private (
    id                text PRIMARY KEY REFERENCES submissions (id) ON DELETE CASCADE,
    ip_prefix_hash    text NOT NULL,  -- HMAC(ip key, /24 or /48 prefix)
    manage_token_hash text NOT NULL,  -- sha256 of the manage token
    user_agent        text NOT NULL DEFAULT '',
    check_failures    jsonb NOT NULL DEFAULT '[]',
    private_digests   jsonb NOT NULL DEFAULT '{}', -- public id -> HMAC(root pepper, client digest)
    expires_at        timestamptz
);

CREATE TABLE tombstones (
    id         text PRIMARY KEY,
    deleted_at timestamptz NOT NULL DEFAULT now(),
    actor      text NOT NULL,
    reason     text NOT NULL DEFAULT ''
);

-- Append-only log of operator actions.
CREATE TABLE admin_actions (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at            timestamptz NOT NULL DEFAULT now(),
    actor         text NOT NULL,
    action        text NOT NULL,
    submission_id text NOT NULL,
    reason        text NOT NULL DEFAULT ''
);
