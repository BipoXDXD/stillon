package api

import _ "embed"

// OpenAPIYAML contém a especificação OpenAPI 3.1 canônica da API do StillOn.
//
//go:embed openapi.yaml
var OpenAPIYAML []byte
