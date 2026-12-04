// Package api embeds the public torus results API specification, so a
// server or client built against this module can check its requests and
// responses against the exact spec of the version it uses.
package api

import _ "embed"

// OpenAPI is openapi.yaml: the OpenAPI 3.1 description of the public API.
//
//go:embed openapi.yaml
var OpenAPI []byte
