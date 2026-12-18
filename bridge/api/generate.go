// Package api holds the OpenAPI spec of the bridge's admin API (openapi.yaml,
// the source of truth) and the types and interfaces generated from it.
package api

//go:generate go tool oapi-codegen -config oapi-codegen.yaml openapi.yaml
