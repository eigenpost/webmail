// Package config holds the operator configuration: the YAML
// file named by EIGENPOST_CONFIG, read once at start-up and immutable after,
// with the sign-in and add-account access lists, the per-domain and default
// mail servers, the failure limits and the trusted proxies. It also holds
// configuration-level sentinel errors shared between cmd/server and the REST
// handlers.
package config
