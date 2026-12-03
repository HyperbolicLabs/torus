# Security policy

## Reporting a vulnerability

Please do not open a public issue for security problems. Report them
privately in either of these ways:

- **GitHub:** [report a vulnerability](https://github.com/HyperbolicLabs/torus/security/advisories/new)
  (GitHub private vulnerability reporting). This is the preferred channel.
- **Email:** security@hyperbolic.ai

Include what you found, how to reproduce it, and the version (`torus version`)
or commit. We will acknowledge your report within 3 business days and keep
you updated until it is fixed.

## Disclosure

We follow coordinated disclosure with a 90-day deadline. We aim to ship a
fix and publish a GitHub security advisory well within 90 days of your
report, and we credit reporters unless they prefer otherwise. If a fix takes
longer, we will agree a new date with you before the deadline passes.

## Supported versions

torus is pre-1.0. Only the latest release gets security fixes, and the
hosted service at torus.hyperbolic.ai always runs a recent release.

## Scope

In scope:

- **The `torus` CLI**, in particular anything that leaks a raw hardware
  identifier (serial number, GPU UUID, MAC address, NIC GUID), a hostname or
  an IP address into a submission, or that runs commands it should not.
- **`install.sh`** and the release artifacts: checksum or signature
  verification that can be bypassed, or unsafe install behavior.
- **The results server** (`cmd/torus-server`) and the hosted service at
  `torus.hyperbolic.ai`: injection, authentication bypass, access to
  private or quarantined results, ways to de-anonymize submitters, or
  re-identifying hardware from published digests.

Out of scope:

- Submitting fake or implausible benchmark results. That is an abuse
  problem, not a vulnerability; please use the "benchmark discrepancy" issue
  form instead.
- Denial of service by flooding the public API, and findings from automated
  scanners without a demonstrated impact.
- Vulnerabilities in nccl-tests, NCCL, the NVIDIA driver or other upstream
  software; please report those to their maintainers.
