# api

`openapi.yaml` (OpenAPI 3.1) is the source of truth for the public torus
results API. Its `Submission` schema mirrors `pkg/schema/v1alpha1`; change both
in the same PR (see [CONTRIBUTING.md](../CONTRIBUTING.md#changing-the-submission-schema)).
`admin.openapi.yaml` is the unstable, loopback-only operator API.
Lint with `npx @redocly/cli lint api/openapi.yaml api/admin.openapi.yaml`.
