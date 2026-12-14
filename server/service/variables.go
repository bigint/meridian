package service

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"strconv"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/vault"
)

// variablesError is a service's variables that would not seal, open or read.
type variablesError struct {
	Service uuid.UUID
	Err     error
}

func (e *variablesError) Error() string {
	return fmt.Sprintf("service %s: variables: %s", e.Service, e.Err)
}

func (e *variablesError) Unwrap() error {
	return e.Err
}

// Names is what Env tells a container about where it runs.
type Names struct {
	Service       string
	PublicDomain  string
	PrivateDomain string
	Node          string
	Region        string
	Commit        string
}

// Env: Meridian's own names win over any the user set.
func Env(settings Settings, vars map[string]string, names Names) map[string]string {
	env := maps.Clone(vars)
	if env == nil {
		env = map[string]string{}
	}
	env["PORT"] = strconv.FormatInt(settings.Port, 10)
	env["MERIDIAN_SERVICE_NAME"] = names.Service
	env["MERIDIAN_PRIVATE_DOMAIN"] = names.PrivateDomain
	env["MERIDIAN_NODE_NAME"] = names.Node
	if names.Region != "" {
		env["MERIDIAN_REGION"] = names.Region
	}
	if names.Commit != "" {
		env["MERIDIAN_GIT_COMMIT_SHA"] = names.Commit
	}
	if names.PublicDomain != "" {
		env["MERIDIAN_PUBLIC_DOMAIN"] = names.PublicDomain
	}
	return env
}

// SealDeploymentVariables binds them to the service: they open for no other.
func SealDeploymentVariables(v *vault.Vault, service uuid.UUID, vars map[string]string) ([]byte, error) {
	if vars == nil {
		vars = map[string]string{}
	}
	plain, err := json.Marshal(vars, json.Deterministic(true))
	if err != nil {
		return nil, &variablesError{Service: service, Err: err}
	}
	sealed, err := v.Seal(vault.BindingDeployment(service), plain)
	if err != nil {
		return nil, &variablesError{Service: service, Err: err}
	}
	return sealed, nil
}

// OpenDeploymentVariables opens what SealDeploymentVariables sealed.
func OpenDeploymentVariables(v *vault.Vault, service uuid.UUID, sealed []byte) (map[string]string, error) {
	plain, err := v.Open(vault.BindingDeployment(service), sealed)
	if err != nil {
		return nil, &variablesError{Service: service, Err: err}
	}
	var vars map[string]string
	if err := json.Unmarshal(plain, &vars); err != nil {
		return nil, &variablesError{Service: service, Err: err}
	}
	if vars == nil {
		vars = map[string]string{}
	}
	return vars, nil
}

// SealVariable seals one variable, bound to its service and name.
func SealVariable(v *vault.Vault, service uuid.UUID, name string, value string) ([]byte, error) {
	sealed, err := v.SealString(vault.BindingVariable(service, name), value)
	if err != nil {
		return nil, &variablesError{Service: service, Err: err}
	}
	return sealed, nil
}

// OpenVariable opens what SealVariable sealed.
func OpenVariable(v *vault.Vault, service uuid.UUID, name string, sealed []byte) (string, error) {
	value, err := v.OpenString(vault.BindingVariable(service, name), sealed)
	if err != nil {
		return "", &variablesError{Service: service, Err: err}
	}
	return value, nil
}
