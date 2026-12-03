package service

import (
	"encoding/json"
	"fmt"
	"maps"
	"strconv"

	"github.com/bigint/meridian/server/internal/vault"
)

// Names are what Meridian tells a service about itself.
type Names struct {
	Service, Project, PublicDomain string
}

// Env is the environment a service's container gets: the user's variables,
// with Meridian's own names on top of any the user set.
func Env(s Settings, vars map[string]string, names Names) map[string]string {
	env := maps.Clone(vars)
	if env == nil {
		env = map[string]string{}
	}
	env["PORT"] = strconv.Itoa(s.Port)
	env["MERIDIAN_SERVICE_NAME"] = names.Service
	env["MERIDIAN_PROJECT_NAME"] = names.Project
	if names.PublicDomain != "" {
		env["MERIDIAN_PUBLIC_DOMAIN"] = names.PublicDomain
	}
	return env
}

func deploymentAAD(serviceID int64) string {
	return fmt.Sprintf("service/%d/deployment", serviceID)
}

// Seal encrypts a deployment's variables, bound to serviceID: they open for
// no other service.
func Seal(v *vault.Vault, serviceID int64, vars map[string]string) (nonce, ct []byte, err error) {
	if vars == nil {
		vars = map[string]string{}
	}
	plain, err := json.Marshal(vars)
	if err != nil {
		return nil, nil, err
	}
	return v.SealFor(deploymentAAD(serviceID), string(plain))
}

// Open decrypts variables Seal sealed for the same service.
func Open(v *vault.Vault, serviceID int64, nonce, ct []byte) (map[string]string, error) {
	plain, err := v.OpenFor(deploymentAAD(serviceID), nonce, ct)
	if err != nil {
		return nil, err
	}
	var vars map[string]string
	if err := json.Unmarshal([]byte(plain), &vars); err != nil {
		return nil, fmt.Errorf("service %d: variables: %w", serviceID, err)
	}
	return vars, nil
}

func variableAAD(serviceID int64, name string) string {
	return fmt.Sprintf("service/%d/variable/%s", serviceID, name)
}

// SealVariable encrypts one of a service's variables as it is stored, bound
// to the service and the name.
func SealVariable(v *vault.Vault, serviceID int64, name, value string) (nonce, ct []byte, err error) {
	return v.SealFor(variableAAD(serviceID, name), value)
}

// OpenVariable decrypts a variable SealVariable sealed.
func OpenVariable(v *vault.Vault, serviceID int64, name string, nonce, ct []byte) (string, error) {
	return v.OpenFor(variableAAD(serviceID, name), nonce, ct)
}
