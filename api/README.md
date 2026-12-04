# api

`openapi.yaml` (OpenAPI 3.1) is the source of truth for the public torus
results API. Its `Submission` schema mirrors `pkg/schema/v1alpha1`; change both
in the same PR (see [CONTRIBUTING.md](../CONTRIBUTING.md#changing-the-submission-schema)).
The hosted service imports it as `api.OpenAPI` and is tested against it,
and CI validates the golden payloads in
`pkg/schema/v1alpha1/schematest` against its `Submission` schema.
Lint with `npx @redocly/cli lint api/openapi.yaml`.
