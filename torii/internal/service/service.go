// Package service holds the record shared by the router, the access log and
// the control API. It is its own package so router and accesslog can both
// use it without importing each other.
package service

// Service is one routed application. It is also the state file's record.
type Service struct {
	Name              string   `json:"name"`
	Target            string   `json:"target"`
	Hosts             []string `json:"hosts"`
	TLS               bool     `json:"tls"`
	LogRequestHeaders []string `json:"log_request_headers"`
}
