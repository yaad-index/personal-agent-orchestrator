package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// SecretsDir is the node's secrets directory, beside pao.yaml: the one place a
// secret entry an agent writes may read its value from (ADR-0137 point 6).
const SecretsDir = "secrets"

// SecretsDirOf is the secrets directory of the configuration at path.
func SecretsDirOf(path string) string { return filepath.Join(filepath.Dir(path), SecretsDir) }

// InSecretsDir reports whether file, as an entry writes it (relative to root,
// the configuration folder, or absolute), names a file inside root's secrets
// directory. It judges the name alone: a link is not followed.
func InSecretsDir(root, file string) bool {
	if file == "" {
		return false
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	rel, err := filepath.Rel(filepath.Join(root, SecretsDir), filepath.Clean(file))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// EditSecret creates, replaces or removes the secret entry name under
// secrets: in pao.yaml, from its complete YAML mapping: env or file, inject
// and tags. It never carries a value (ADR-0137 point 6): an entry names where
// the operator puts it. A file it names must lie in the secrets directory, so
// an entry with inject can never send some other file the node reads to a
// host. The entry's name: may be left out; when given it must be name.
func EditSecret(edit Edit, name, text string) Change {
	return Change{fn: func(m *model) error {
		if name == "" {
			return errors.New("a secret needs a name")
		}
		var o Orchestrator
		if err := decodeStrict("pao.yaml", m.current(), &o); err != nil {
			return err
		}
		if err := edit.check(name, slices.ContainsFunc(o.Secrets, func(s Secret) bool { return s.Name == name })); err != nil {
			return err
		}
		if edit == Remove {
			if text != "" {
				return errors.New("remove takes no definition")
			}
			return SecretChange(name, nil).fn(m)
		}
		var s Secret
		if err := decodeEdit(edit, text, &s); err != nil {
			return err
		}
		if s.Name != "" && s.Name != name {
			return errors.New("secret name does not match")
		}
		if s.Env != "" && slices.Contains(o.heldEnvs(name), s.Env) {
			return fmt.Errorf("secret %q: variable %s already holds another of the node's credentials", name, s.Env)
		}
		if s.File != "" && !InSecretsDir(m.root, s.File) {
			return fmt.Errorf("secret %q: file %q is outside the node's secrets directory; name a file under %s/", name, s.File, SecretsDir)
		}
		def, err := definition(edit, text)
		if err != nil {
			return err
		}
		node := def.(*yaml.Node)
		if s.Name == "" {
			node.Content = append([]*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: name},
			}, node.Content...)
		}
		return SecretChange(name, node).fn(m)
	}}
}

// heldEnvs are the variables of pao's environment that hold a credential
// other than the secret except's: the local channel's token, a provider's or
// a server's credential, and another secret's value. An entry an agent writes
// never names one, so no entry with inject can send it to a host.
func (o Orchestrator) heldEnvs(except string) []string {
	out := append([]string{}, o.MCPCredentialEnvs()...)
	if o.TokenEnv != "" {
		out = append(out, o.TokenEnv)
	}
	for _, p := range o.Providers {
		if p.CredentialEnv != "" {
			out = append(out, p.CredentialEnv)
		}
	}
	for _, s := range o.Secrets {
		if s.Name != except && s.Env != "" {
			out = append(out, s.Env)
		}
	}
	return out
}

// SavedSecret is the secret entry name as pao.yaml holds it now, whether or not
// the node has taken it yet (a secret entry is taken at start), with a file
// resolved against the configuration folder.
func (s *Store) SavedSecret(name string) (Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var o Orchestrator
	if err := decodeFile(s.path, &o); err != nil {
		// A decoder error can quote unrelated configuration.
		return Secret{}, errors.New("cannot read the secret entries from the configuration")
	}
	sec, ok := o.Secret(name)
	if !ok {
		return Secret{}, fmt.Errorf("no secret named %q is configured", name)
	}
	sec.resolveFile(s.path)
	return sec, nil
}

// resolveFile resolves the secret's file against the folder of the
// configuration at path, and confines its read to the secrets directory when
// it lies there.
func (s *Secret) resolveFile(path string) {
	if s.File == "" {
		return
	}
	if InSecretsDir(filepath.Dir(path), s.File) {
		s.Confine = SecretsDirOf(path)
	}
	if !filepath.IsAbs(s.File) {
		s.File = filepath.Join(filepath.Dir(path), s.File)
	}
}

// SecretsDir is the secrets directory of the store's configuration folder.
func (s *Store) SecretsDir() string { return SecretsDirOf(s.path) }

// Path is the file the store writes, pao.yaml.
func (s *Store) Path() string { return s.path }
