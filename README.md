# torus

Open GPU benchmarks. One command runs NVIDIA
[nccl-tests](https://github.com/NVIDIA/nccl-tests) on your GPU host. Results
stay on your machine unless you choose to publish them.

```sh
curl -fsSL https://torus.hyperbolic.ai/install.sh | sh -s -- bench --ui
```

It needs nccl-tests on the host: torus uses the build on `PATH` (including
the `all_reduce_perf_mpi` that NVIDIA's NGC containers ship) or in a
common location (`/usr/local/nccl-tests/build`, `/opt/nccl-tests/build`,
`~/nccl-tests/build`), or one you name with `--nccl-tests-dir` or
`TORUS_NCCL_TESTS_DIR`. If it finds none it stops and says how to build it;
it never downloads or builds anything itself.

This runs nccl-tests across all GPUs on the host, prints the results, saves
them under your cache directory, and prints a link that shows them on the
torus site. The result is encoded in the link's fragment (after `#`), which
browsers never send to a server: opening it uploads nothing. The installer
verifies the binary's checksum (and its Sigstore signature if `cosign` is
installed) and installs to `~/.local/bin` without sudo. No account is needed
([signing in](#signing-in) is optional).
Release binaries are built for Linux (amd64 and arm64); they are also on the
[releases page](https://github.com/HyperbolicLabs/torus/releases).

## Publishing and privacy

Nothing is sent anywhere unless you ask:

```sh
torus bench                   # run, print, save locally
torus bench --ui              # print a private preview with a Publish button
torus bench --json            # print the result document to stdout
torus bench --submit          # publish to the public results
torus submit RESULT.json      # publish a result you saved earlier
torus link RESULT.json        # print a view link for a saved result
torus link --publishable RESULT.json  # reopen the private publishable preview
torus inventory               # just the hardware inventory
torus bench --submit --anonymous   # publish without your account (see Signing in)
```

Anyone with the private preview link can read and publish the full submission, including hardware digests and environment settings. Open it and click **Publish anonymously** to upload. Use `torus link RESULT.json` to share only the display data. Oversized runs get a display-only preview and can still be published with `torus submit`.

`--no-cpu` and `--no-memory` leave those out of the result, the link and any
submission; the site shows them as hidden.

An anonymous submission returns a one-time manage token, saved to
`~/.config/torus/receipts.jsonl`, which lets you delete the result later.

## Signing in

An account is optional. A torus account is your Hyperbolic account:

```sh
torus login                   # sign in in a browser; --no-browser just prints the link
torus whoami                  # the account and owner results are submitted as
torus logout                  # revoke this machine's token and forget it
```

`torus login` prints a one-time code and a link. On a desktop it opens the
link in your browser; over ssh or on a headless host, open it on any device
and confirm the code there, then pick whether results belong to you or to
one of your organizations. To show you which machine is asking, the request
carries its hostname, OS, architecture and torus version; none of that is
part of any result.

Signed in, `torus bench --submit` and `torus submit` publish as your account
and say so before they send anything (`submitting as Acme Labs (org)`). The
account owns those results, so you manage and delete them on the website and
no manage token is issued. Pass `--anonymous` to submit without your
account. If the token has expired or been revoked, nothing is submitted:
torus tells you to run `torus login` again or to pass `--anonymous`.

The token is kept in `credentials.json` next to the receipts
(`~/.config/torus`, or `$XDG_CONFIG_HOME/torus`), readable only by you and
never printed. It lapses after 30 days without use and after 90 days at
most; `torus logout` revokes it at once (offline, it only forgets it). Each
site has its own token: `login`, `logout` and `whoami` use the same site as
submitting, chosen by `--endpoint` or `TORUS_ENDPOINT` (the installer sets it
from `TORUS_SITE`), so `torus login --endpoint https://torus.staging.hyperbolic.ai`
signs in to staging only. For automation, `TORUS_TOKEN` supplies a token
directly and takes precedence over the stored one.

## Multi-node

torus never scans your network. A run spans several hosts only when you name
them or a scheduler has already allocated them:

```sh
torus bench --hosts gpu-a,gpu-b       # over ssh
torus bench --hostfile hosts.txt      # OpenMPI-style hostfile
torus bench                           # with an MPI hostfile present: discovered automatically
torus bench --single-node             # ignore any allocation; benchmark this host only
```

Discovery order: `--hosts`, `--hostfile`, then an MPI
hostfile (`OMPI_MCA_orte_default_hostfile` or `/etc/mpi/hostfile`), then this
host alone. Multi-node runs need non-interactive ssh to every host (your `~/.ssh/config`
and agent are used; override with `--ssh-identity`, `--ssh-user`,
`--ssh-port`), OpenMPI's
`mpirun`, MPI-enabled nccl-tests at the same path on every host, and matching
GPUs and drivers. torus also runs an intra-node all_reduce on each host, so a
slow fabric can be told apart from a slow host (`--baseline=false` skips it).

## What gets collected

- GPU model, SKU, memory and power limit; NVLink/PCIe topology
- RDMA NICs (link type, rate)
- driver, CUDA, NCCL and nccl-tests versions; `NCCL_*` settings (address-bearing values redacted)
- optional: CPU model and memory size (`--no-cpu`, `--no-memory` to omit)
- labels you add, e.g. `--label rack=a12` (`provider` and `region` are
  reserved until submissions are authenticated, since they can't be verified)
- nccl-tests results for all_reduce, all_gather, reduce_scatter, alltoall, sendrecv

Serial numbers, UUIDs, MACs/GUIDs and hostnames **never leave the machine**.
Each hardware identifier is replaced with a domain-separated SHA-256 digest,
and the service re-keys these with a private key before publishing anything.
The service sees the IP address you submit from; it stores nothing
derived from it and does not log it. See
[docs/schema.md](docs/schema.md) for the format and
[api/openapi.yaml](api/openapi.yaml) for the API.

## Building

```sh
make test
make build-linux    # static linux/amd64 and linux/arm64 binaries in bin/
```

## What's open

| Open source here (Apache-2.0) | Hosted by Hyperbolic (proprietary) |
|---|---|
| the `torus` CLI and everything it runs and collects | the results service at https://torus.hyperbolic.ai: API server, storage, web pages |
| the submission format, [`pkg/schema/v1alpha1`](pkg/schema/v1alpha1), and its golden payloads | moderation and operator tooling |
| the public API contract, [`api/openapi.yaml`](api/openapi.yaml) | |
| `install.sh` and the signed release pipeline | |

Everything a result is made of, and how it is sent, is in this
repository: you can read exactly what leaves your machine, build the CLI
yourself, and talk to the API with any client. The service imports this
module like any other consumer.

The results server was open source up to v0.6.1; that code stays available
under Apache-2.0 in this repository's history (the parent of the commit
that moved it). Self-hosting is no longer supported.

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security issues privately
([SECURITY.md](SECURITY.md)).

## License

Apache-2.0. See [LICENSE](LICENSE).
