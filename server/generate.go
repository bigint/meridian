package server

//go:generate go tool sqlc generate
//go:generate go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
