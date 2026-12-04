# torus — design (v0.1, 2026-12-02)

torus is an open-source CLI and results service for GPU interconnect
benchmarks. Anyone runs one command on a GPU host; it runs NVIDIA nccl-tests,
collects a privacy-preserving hardware inventory, and keeps the result local
unless the user publishes it to a public page hosted by Hyperbolic. The
service is free.

```sh
curl -fsSL https://torus.hyperbolic.ai/install.sh | sh -s -- bench --ui
```

## Goals

- **v1:** one command → NCCL results on a public page, filterable by SKU
  (H100, H200, B200, B300, GB300, RTX PRO 6000…), with optional CPU/memory.
- Results attach to **component → host → fabric** identities that are layered
  like container image layers, so hardware can be tracked as it moves between
  hosts, fabrics and providers.
- **Auth is optional.** Anonymous users get real value; signing up lifts limits
  and earns trust badges.
- Later: a provider API (ComputeSDK-style adapters) that measures VM spin-up
  time and then runs `torus bench`.

Non-goals for v1: provider adapters, attestation, pricing.

## CLI

| Command | What it does |
|---|---|
| `torus bench` | runs the default suite (NCCL in v1); results stay local unless `--submit` |
| `torus bench nccl [flags]` | explicit suite; `--ui`, `--submit`, `--json`, `--output`, `--ops`, `--no-cpu`, `--no-memory`, `--label k=v` |
| `torus submit FILE` / `torus link FILE` | publish a saved result / print a view link for it |
| `torus inventory` | prints the host inventory JSON (nothing leaves the machine) |
| `torus login` / `logout` / `whoami` | optional sign-in with a Hyperbolic account (device flow); see [Accounts](#accounts) |
| `torus verify <id>` (later) | re-checks a published result's signature offline |

### Accounts

A torus account is a Hyperbolic account. Signing in is optional and never
needed to run, view or anonymously publish a result.

`torus login` runs a device flow that the site serves itself (RFC 8628's
shape with JSON bodies; `POST /v1/device/code`, then polling
`POST /v1/device/token` at the given interval, adding 5 s on `slow_down`,
until approval, denial, expiry or Ctrl-C). It prints the one-time code and
the link, and opens the link only on a local desktop: `open` on macOS,
`xdg-open` on Linux when `$DISPLAY` or `$WAYLAND_DISPLAY` is set, never when
`$SSH_CONNECTION` or `$SSH_TTY` is set or with `--no-browser`. The approval
page picks the owner the token acts as: the user personally or one of their
organizations. The request carries the machine's hostname, OS, arch and
torus version so that page can say which machine is asking.

The token (`tat_...`) is stored in `credentials.json` in the CLI's config
directory (`os.UserConfigDir()/torus`, `~/.config/torus` on Linux, beside
`receipts.jsonl`), mode 0600 in a 0700 directory, written atomically, keyed
by site (`{"sites":{"https://torus.hyperbolic.ai":{"token","user","owner","expires_at"}}}`)
so production and staging tokens coexist. It is never printed. Tokens lapse
after 30 days unused and 90 days at most. `torus logout` revokes the token
(`DELETE /v1/me/tokens/current`) and deletes it; offline it only deletes it
and warns. `torus whoami` asks `GET /v1/me` and prints the account, the
owner and the expiry.

**Which site.** Submitting has always targeted `--endpoint`, else
`$TORUS_ENDPOINT` (install.sh sets it from `TORUS_SITE`), else
`https://torus.hyperbolic.ai/v1/submissions`. `login`, `logout` and `whoami`
take the same flag with the same default, and the site is that endpoint's
scheme and host (as for view links), so a site root works too. A credential
is only ever sent to the site that issued it.

**Submitting signed in.** `bench --submit` and `submit` send the site's
token as `Authorization: Bearer`, print `submitting as <owner> · --anonymous
to submit without your account` first, and `submitted as <owner>: <url>`
after. The account owns the result (deletable from the website), so no
manage token is issued. `--anonymous` sends no token and keeps the
anonymous behavior (a manage token saved to `receipts.jsonl`). A 401 means
the token expired or was revoked: nothing is submitted, and torus says to
run `torus login` or pass `--anonymous`; it never retries anonymously on its
own. `$TORUS_TOKEN`, for automation, takes precedence over the stored
token. Ownership is not part of the submission document: the schema is
unchanged, and the same document submitted anonymously or signed in is the
same document.

### Multi-node

torus learns **where it is running** and uses the host allocation that
environment has already made; otherwise the hosts are named explicitly.
**torus never scans the network.** Precedence:

1. `--hosts a,b` or `--hostfile f` (OpenMPI format); `--single-node` forces
   a single-node run
2. environment detectors, in order. The first match wins and is recorded as
   `fabric.discovery`.
3. otherwise this host alone

A detector is one small Go type (`cluster.Detector`: `Source()` and
`Detect(ctx, getenv)`). v1 ships a single generic detector, the MPI hostfile
(`OMPI_MCA_orte_default_hostfile`, or `/etc/mpi/hostfile` as written by the
Kubeflow MPI operator). New environments are additive, one detector each:
cloud instance groups (peer metadata), Kubernetes MPIJob, cloud instance
metadata. The same mechanism can later label the provider and region a run
came from, once submissions are authenticated: until then `provider` and
`region` labels are reserved, because an anonymous one can't be verified.

SSH uses the user's own config and agent, with `--ssh-identity`,
`--ssh-user` and `--ssh-port` passed identically to ssh, scp and `mpirun`'s
launcher (`plm_rsh_args`). Host key checking is never weakened. Flow: copy
torus to each host, collect each host's inventory, reject mixed fleets (GPU count, SKU,
driver), run an intra-node all_reduce baseline on every host in parallel, then
run the collectives with `mpirun` at one rank per GPU. The submission carries
`hosts[]` and a `fabric` digest composed from the host digests. Baselines are
host-scoped runs tagged with `hostDigest`, so a slow fabric can be told apart
from a slow host.

Verified on two 8× H200 VMs on RoCE (16 ranks), 2026-12-03:

| op | fabric peak busbw (GB/s) |
|---|---|
| per-host baseline all_reduce | 480.6 / 480.1 |
| all_reduce | 489.3 |
| all_gather | 324.9 |
| reduce_scatter | 351.4 |
| alltoall | 55.9 |
| sendrecv | 34.2 |

The physical host behind the earlier single-node VM showed up with the same
host digest in this new VM. The identity is stable across re-provisioning.

**Plausibility lesson:** the inter-node all_reduce algbw (261 GB/s per node)
exceeds 8× the NIC rate the VM reports (200 Gb/s per port). The reported rate
is not trustworthy inside VMs (SR-IOV functions). Inter-node bounds therefore
come from a curated per-fabric-class table with wide tolerance, and the
reported NIC rate is informational only.

`bench` is the verb and the suite is the noun, so future suites
(`torus bench nvbandwidth`, `torus bench ib`) slot in without new top-level
commands. The CLI never creates VMs. Spin-up timing belongs to the provider
harness (v2), which calls `torus bench` once a VM is ready.

**Language: Go**, built with `CGO_ENABLED=0` (a 6 MB static binary). Inventory
comes from `nvidia-smi -q -x`, sysfs and procfs, not NVML, so there's no
glibc/dlopen coupling. Rust offers nothing extra here: both languages'
NVML bindings dlopen `libnvidia-ml`, and the benchmark itself is the
nccl-tests binary. The GPU ecosystem tooling (device plugin, DCGM exporter,
go-nvtrust) is also Go.

## Repositories

| Repo | Visibility | Contents |
|---|---|---|
| `HyperbolicLabs/torus` | **public**, Apache-2.0, DCO | CLI, schema and golden payloads, public API spec, install.sh |
| `HyperbolicLabs/torus-server` | private | the hosted results service: API server, store, web pages, plausibility checks, SKU bounds, admin API |
| Hyperbolic's deployment config | private | hosting torus.hyperbolic.ai: deployment, secrets (pepper), edge rate limits |

**Open client, open data, hosted service.** Everything that decides what
leaves a machine (collection, digests, the wire format) and how it is sent
is open, so anyone can audit a submission and talk to the API with any
client. The service that stores and shows results is Hyperbolic's, and
imports this module like any other consumer: `pkg/schema/v1alpha1` for the
format, `pkg/schema/v1alpha1/schematest` for the golden payloads it is
tested against, `api` for the spec, `pkg/cpuid` and `pkg/share` for CPU
names and the private-link format. Its own guarantees (bounded request
cost, no data derived from client IP addresses, a copy of a document
grants nothing) are documented in the API spec, not here. The server was
open source up to v0.6.1 and stays available under Apache-2.0 in this
repository's history.

Published results are licensed CDLA-Permissive-2.0 (accepted on first submit).

Repo layout:

```
cmd/torus/                CLI
pkg/schema/v1alpha1/      wire types
internal/collect/         inventory (nvidia-smi XML, sysfs IB/RoCE, lscpu, meminfo)
internal/nccl/            resolve/run/parse nccl-tests
internal/cluster/         multi-node discovery and ssh
internal/identity/        layered digests
internal/submit/          HTTP client
internal/auth/            sign-in (device flow), stored credentials
pkg/cpuid/                CPU microarchitecture names
pkg/share/                private-link fragment format
pkg/schema/v1alpha1/schematest/  golden payloads (the service tests against them)
api/                      the embedded OpenAPI spec
api/openapi.yaml          source of truth for the public API
```

## Identity and lineage ("docker layers for hardware")

1. **Component digest (client side):** `sha256("torus/v1alpha1|<kind>|" + id)`
   for the GPU UUID, NIC node GUID / permanent MAC, board serial, NVSwitch
   serial and DIMM serial. Raw identifiers never leave the host. CPU model is
   an attribute, not an identity.
2. **Public ID (server side):** `kind_ + base32(HMAC(pepper_vN, digest))`.
   NIC MACs and board serials have small search spaces, so an unkeyed hash
   could be brute-forced. The pepper also prevents cross-site linking. The
   pepper lives in KMS; rotating it means a planned re-key migration.
3. **Host digest:** hash of the sorted identity-bearing component digests.
   `host_config` adds topology (NVLink matrix, GPU↔NIC affinity keyed by
   component, not bus ID), so recabling makes a new config, not a new host.
4. **Fabric digest:** hash of the sorted host digests; `fabric_config` adds
   link layer, rate and rails.
5. **Lineage:** a new host digest is matched against existing hosts by
   Jaccard overlap of components (GPUs weighted 2×). If J ≥ 0.5 it gets
   `parent` plus `lineage_id` and a stored diff, which is how "GPU swapped in
   host X" or "host moved to provider Y" becomes a timeline. A component that
   appears in two lineages at overlapping times is flagged (spoof or
   migration).

Lineage built from anonymous submissions is labelled *reported*. Lineage from
the provider harness is labelled *measured*.

## Trust, optional auth and anti-spam

| Tier | How | What they get |
|---|---|---|
| **anonymous** (default) | nothing to sign up for; per-install ed25519 key created silently; rate limited at the edge | an **immediate private result page** (unlisted URL) showing their numbers plotted against the SKU distribution and percentile, and a downloadable JSON. After passing auto-checks it joins the public list under a "community" toggle (72h hold, or sooner if corroborated by other hosts). |
| **registered** | `torus login` (device flow); results owned by the account (a person or an organization) | listed by default after auto-checks, higher limits, history of their hosts, delete their own results from the website |
| **verified** | run launched by Hyperbolic's harness / provider org key | "verified" badge; feeds SKU headline numbers |
| **attested** (orthogonal) | NVIDIA nvtrust report bound to the payload hash (CC-mode GPUs) | "attested" badge |

**Public auto-checks** (open source, so anyone can see why a result was
rejected):
- busbw ≤ 1.05 × the theoretical bound for the SKU and link (NVLink gen ×
  links intra-node; NIC count × rate inter-node)
- reported SKU consistent with the PCI device ID, memory size and GPU count
- internal consistency: algbw saturates; busbw = algbw × 2(n−1)/n for
  all_reduce; `#wrong` = 0; avg line matches rows
- the server recomputes every summary from the rows; client numbers are never
  trusted
- dedupe on payload digest; repeated hosts are visible through host digests

The server classifies every submission with a list of rules
(in the hosted service), each reporting findings of one of two
severities:

- **unranked**: the data is plausible but not a comparable interconnect
  measurement: one GPU, a SKU with no known bandwidth bound, a run with
  nccl-tests' correctness check off, or no all_reduce across every GPU.
  Reachable by link, never listed; the page and API say why (`notes`).
- **quarantined**: the data contradicts itself or physics: rows that break
  nccl-tests' own arithmetic (algbw = size/time, busbw = algbw × the op's
  factor for the run's ranks), ranks that don't match the hosts, busbw over
  the SKU's intra-node bound, or wrong results. Reachable by link, never
  listed; operators review the reasons through the admin API.

Quarantine outranks unranked. A new rule is one function and a test.

Verdicts are a function of the stored document, and each row records the
`rules_version` that produced it. When a change can alter a verdict, bump
`rulesVersion`: every server reclassifies older rows at startup and every 10
minutes (so rows written by old replicas during a rolling deploy are caught),
logging each status change to `admin_actions` as actor `rules` with the
previous status. Payloads are never modified, and a submission an operator
has acted on keeps the operator's decision.

**Headline numbers per SKU** use the median of verified results (falling back
to registered), grouped by `ncclTestsVersion`, so binaries built from
different nccl-tests versions aren't mixed. torus doesn't choose that
version: it uses the nccl-tests the host has.

## Data model (Postgres)

`skus`, `components`, `hosts(lineage_id, parent_id, diff)`, `host_configs`,
`host_components(first_seen, last_seen)`, `fabrics`, `fabric_hosts`,
`submitters`, `submitter_keys`, `submissions(payload_digest unique, trust,
status)`, `runs`, `nccl_results`, `nccl_rows`, and a materialized
`result_cards` view indexed on `(sku, op, nodes, gpus_per_node, plateau desc)`.
Private columns: raw payload (stored in object storage), account PII,
quarantine reasons. The default list shows the latest run per host lineage so
one host can't flood the list.

## API (OpenAPI 3.1 first)

- `POST /v1/submissions` (signed, idempotent on payload digest) →
  `{id, url, status}`. Anonymous submissions get `201` with their private URL, a
  status (`listed`, `unranked` or `quarantined`) and a one-time manage token for deletion.
  With an account token the response names the `owner` instead and has no
  manage token; a rejected token is a 401.
- `POST /v1/device/code`, `POST /v1/device/token` (sign-in),
  `GET /v1/me`, `DELETE /v1/me/tokens/current` (sign-out)
- `GET /v1/results?sku=&op=&nodes=&trust=&sort=`, `GET /v1/results/{id}[/raw]`
- `GET /v1/hosts/{id}[/timeline|/lineage]`,
  `GET /v1/components/{id}/timeline`, `GET /v1/fabrics/{id}`
- `GET /v1/skus`, `POST /v1/keys`, `DELETE /v1/submissions/{id}`
- **v2 provider API:** a `ProviderAdapter` Go interface
  (`Create/Get/Exec/Destroy/List`, ComputeSDK-style). The harness owns the
  clock and records phases
  `requested → accepted → running → ssh_ready → gpu_ready → bench_done → destroyed`.
  It reports median, p95 and success rate; failures count against the
  provider and nothing is retried silently. Results are signed by a harness
  KMS key, which is what makes them *verified*.

## The page

A single page, server-rendered Go templates (no JS needed to read). Visual
language matches hyperbolic.ai: Geist plus uppercase monospace labels,
#5b25d4 purple, cyan #40ffdd accents, a dot-grid background, light and dark
themes. The math is real, not decoration: the busbw derivation
(`busbw = algbw · 2(n−1)/n`), the per-SKU roofline bound each result is
plotted against, and the plateau definition. A SKU tab strip sits above a
sortable result list, and each row links to its full JSON. `GET` responses
are cacheable, so a cache in front of the server can absorb read traffic.

## Supply chain

goreleaser builds linux/amd64 and linux/arm64. `checksums.txt` is signed
keyless with cosign (Sigstore bundle), and builds carry GitHub SLSA provenance
via `actions/attest-build-provenance`. `install.sh` is wrapped in `main` (a
truncated download runs nothing), always checks SHA-256, verifies the cosign
identity when cosign is present, installs to `~/.local/bin` without sudo, and
then `exec`s `torus "$@"`. CI actions are pinned by SHA, CI has no
self-hosted runners, and pull request checks use no secrets.

**nccl-tests distribution:** publish prebuilt
`nccl-tests-<ver>-cuda{12,13}-<arch>` tarballs, statically linked against NCCL
and cudart, with SHA-256 hashes compiled into the CLI. The first test run
below shows why: building from source fails on hosts that have the NCCL
runtime but not its headers, which is common. CUDA EULA redistribution
terms for static cudart still need to be confirmed.

## Deployment

The hosted service is deployed from its own private repository; see
`docs/release.md` for how CLI releases reach it.

## Roadmap

- **v0 (done in prototype):** CLI, inventory, parser, layered digests,
  install.sh, first test run on an 8× H200 VM.
- **v0.5:** prebuilt nccl-tests tarballs in CI; payload signing; OpenAPI and
  JSON Schema; golden payloads for H100/B200/B300.
- **v1:** server, Postgres, auto-checks, admin API, anonymous
  and registered tiers, the page, goreleaser/cosign/SLSA, staging → prod.
  Seed with verified runs on Hyperbolic's own fleet. The repo is now
  public.
- **v1.1:** prebuilt MPI-flavored nccl-tests for multi-node, rail and SHARP
  topology, optional attestation. (Multi-node over SSH with discovery has
  already landed.)
- **v2:** provider adapters, spin-up timing leaderboard, community adapters.

## First test run (2026-12-03)

One VM: 8× H200-SXM. Ubuntu 24.04, driver 580.178.04, NCCL
2.32.3, KVM, 8× mlx5 RoCE 200G.

| op | peak busbw (GB/s) |
|---|---|
| all_reduce | 479.6 |
| all_gather | 363.1 |
| reduce_scatter | 362.4 |
| alltoall | 344.5 |
| sendrecv | 366.0 |

The install, inventory and five collectives (8 B → 8 GiB) took 1m43s end to
end. Findings that changed the design:

1. The image ships nccl-tests 2.21.1 on PATH. The first prototype used it but
   reported the pinned version. The payload now records the version the
   binary reports and `ncclTestsSource: pinned|path|custom`.
2. Building a pinned release failed because the NCCL runtime is present
   without `nccl.h`. torus no longer builds or downloads nccl-tests at all
   (see "Choosing nccl-tests").
3. KVM masks the CPU brand (`06/8f`) and there is no DMI board serial in the
   VM, so host identity in VMs relies on GPUs and NICs.
4. `nvidia-smi topo -m` emits ANSI escapes, which we strip.
5. The VM image presets `NCCL_*` tuning variables. These are captured, with
   address-bearing ones redacted, because they affect results.

## Choosing nccl-tests

`nccl.Resolve` picks the build and `nccl.Config.command` decides how to start
it. Each candidate is inspected rather than assumed: torus reads
`all_reduce_perf`'s ELF dynamic section to learn whether it links `libmpi`.

torus never fetches or builds nccl-tests: which version runs is the user's
choice (or their image's), and the result records it.

1. `--nccl-tests-dir`, then `$TORUS_NCCL_TESTS_DIR`, used as given. If it
   can't serve the run (a plain build for a multi-node run), that is an
   error, not a fallback.
2. `all_reduce_perf` on `$PATH`, labelled `path` (images that install
   nccl-tests). `all_reduce_perf_mpi` counts too: NVIDIA's NGC containers
   ship the MPI build under that name (`NAME_SUFFIX=_mpi`), and torus then
   runs every test under its suffixed name.
3. Common build directories, labelled `discovered`:
   `/usr/local/nccl-tests/build`, `/usr/local/nccl-tests`,
   `/opt/nccl-tests/build`, `/opt/nccl-tests`, `~/nccl-tests/build`.

In every directory torus looks for both names, preferring the unsuffixed
one. A candidate that can't serve the run is skipped with its reason. If none
can, torus stops before running anything and says where it looked, what it
skipped and why, and how to build nccl-tests and point torus at it. A
download option may come later; it would be opt-in. Launching follows from the build:

| Build | One host | Across hosts |
|---|---|---|
| plain (`MPI=0`) | run directly, `-g` all GPUs | refused |
| MPI (`MPI=1`) | `mpirun -np 1`, `-g` all GPUs, unbound, Open MPI on loopback | `mpirun`, one rank per GPU |

Both single-host forms are one process driving every GPU, so they measure the
same thing whichever build is found. New launchers (containers, for example)
belong in `Config.command`; new sources (a prebuilt download) are one more
candidate in `Resolve`.

## Open questions

- Domain: `torus.hyperbolic.ai` or a neutral domain (e.g. `torus.dev`) for
  community credibility?
- Publish anonymous results at all, or only via private links until the user
  registers?
- The data license: CDLA-Permissive-2.0 vs CC-BY-4.0.
- Do providers get a right to reply or annotate results about their hardware?
