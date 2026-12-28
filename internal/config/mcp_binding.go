package config

import (
	"errors"
	"fmt"
	"slices"
)

// MCPBindable reserves credentials for delegation to URL upstreams (ADR-0138
// point 3). Only the operator edits this top-level setting in pao.yaml.
type MCPBindable struct {
	Secrets       []string `yaml:"secrets"`
	CredentialEnv []string `yaml:"credential_env"`
}

// MCPCredentialEnvs lists daemon variables to remove before starting agents,
// including credentials reserved for a server that has not been added yet.
func (o Orchestrator) MCPCredentialEnvs() []string {
	names := slices.Clone(o.MCPBindable.CredentialEnv)
	for _, u := range o.MCPUpstreams {
		if u.CredentialEnv != "" && !slices.Contains(names, u.CredentialEnv) {
			names = append(names, u.CredentialEnv)
		}
	}
	return names
}

// CheckMCPBinding checks a proposed agent binding against the node's current
// configuration. Call it for creates and edits before replacing the old entry.
// Operator-written upstreams do not need a mark. This checks credentials only,
// not the caller's authority, the gate or the complete candidate configuration.
func (o Orchestrator) CheckMCPBinding(u MCPUpstream) error {
	if u.URL == "" || len(u.Command) > 0 || u.OAuth != nil || u.PerAgent || u.View || u.Forms != nil {
		return errors.New("only ordinary URL upstreams allow agent bindings")
	}
	if err := checkUpstreamWay(u); err != nil {
		return err
	}
	switch {
	case u.Secret != "":
		if !slices.Contains(o.MCPBindable.Secrets, u.Secret) {
			return fmt.Errorf("secret %q is not marked bindable to MCP servers", u.Secret)
		}
		if err := o.checkMCPSecret(u.Secret); err != nil {
			return err
		}
	case u.CredentialEnv != "":
		if !slices.Contains(o.MCPBindable.CredentialEnv, u.CredentialEnv) {
			return fmt.Errorf("environment variable %q is not marked bindable to MCP servers", u.CredentialEnv)
		}
		if err := o.checkMCPEnv(u.CredentialEnv); err != nil {
			return err
		}
	default:
		return nil
	}
	for _, other := range o.MCPUpstreams {
		if other.Name == u.Name {
			continue
		}
		if (u.Secret != "" && slices.Contains(upstreamSecrets(other), u.Secret)) ||
			(u.CredentialEnv != "" && u.CredentialEnv == other.CredentialEnv) {
			return fmt.Errorf("credential already belongs to MCP server %q", other.Name)
		}
	}
	return nil
}

func (o Orchestrator) checkMCPBindable() error {
	for _, name := range o.MCPBindable.Secrets {
		if err := o.checkMCPSecret(name); err != nil {
			return err
		}
	}
	for _, env := range o.MCPBindable.CredentialEnv {
		if err := o.checkMCPEnv(env); err != nil {
			return err
		}
	}
	return nil
}

func (o Orchestrator) checkMCPSecret(name string) error {
	s, ok := o.Secret(name)
	switch {
	case !ok:
		return fmt.Errorf("no secret named %q is configured", name)
	case len(s.Tags) > 0 || s.Inject != nil:
		return fmt.Errorf("secret %q is available to agents through tags or injection", name)
	case o.BoundToGrant(name) || o.BoundToSSH(name) || o.BoundToAccount(name) || o.BoundToProvider(name) || o.BoundToSpeech(name):
		return fmt.Errorf("secret %q is already reserved for another service", name)
	}
	return o.checkMCPPlace(placeOfSecret(s), name)
}

func (o Orchestrator) checkMCPEnv(env string) error {
	if !envNamePattern.MatchString(env) {
		return errors.New("credential_env must list environment variable names")
	}
	return o.checkMCPPlace(credentialPlace{env: env}, "")
}

// Check the source too. A second name for the same file or variable would
// let an otherwise eligible binding share a task's or another server's secret.
func (o Orchestrator) checkMCPPlace(place credentialPlace, secret string) error {
	for _, s := range o.Secrets {
		if s.Name != secret && placeOfSecret(s) == place {
			return fmt.Errorf("credential source also holds secret %q", s.Name)
		}
	}
	if place.env == "" {
		return nil
	}
	if place.env == o.TokenEnv {
		return errors.New("the node token cannot be bound to an MCP server")
	}
	for _, p := range o.Providers {
		if place.env == p.CredentialEnv {
			return fmt.Errorf("credential belongs to provider %q", p.Name)
		}
	}
	if secret != "" {
		for _, u := range o.MCPUpstreams {
			if place.env == u.CredentialEnv {
				return fmt.Errorf("secret %q shares the credential of MCP server %q", secret, u.Name)
			}
		}
	}
	return nil
}
