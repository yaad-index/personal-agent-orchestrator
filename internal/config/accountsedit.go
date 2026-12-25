package config

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// accountsNote is put once at the top of pao.yaml when pao first rewrites its
// accounts: key, so whoever reads the file knows the rest is theirs.
const (
	accountsMarker = "pao rewrites only the accounts: key of this file"
	accountsNote   = "# " + accountsMarker + ", when accounts are changed\n# in its management UI; everything else, comments included, is left as written."
)

// rootOf returns the top-level mapping of a parsed file, making one of an empty
// file.
func rootOf(doc *yaml.Node) (*yaml.Node, error) {
	if doc.Kind == 0 {
		doc.Kind = yaml.DocumentNode
	}
	if doc.Kind != yaml.DocumentNode {
		return nil, errors.New("not a YAML document")
	}
	if len(doc.Content) == 0 {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("the top level is not a mapping")
	}
	return root, nil
}

// accountsIn reads the accounts: key of a pao.yaml as written, before any path
// is resolved.
func accountsIn(b []byte) ([]Account, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	root, err := rootOf(&doc)
	if err != nil {
		return nil, err
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "accounts" {
			var as []Account
			if err := root.Content[i+1].Decode(&as); err != nil {
				return nil, err
			}
			return as, nil
		}
	}
	return nil, nil
}

// withAccounts is b with its accounts: key replaced by as and the rest kept: the
// other keys, their order and their comments. The key is removed when as is
// empty. A note saying so is added at the top once.
func withAccounts(b []byte, as []Account) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	root, err := rootOf(&doc)
	if err != nil {
		return nil, err
	}
	at := -1
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "accounts" {
			at = i
			break
		}
	}
	switch {
	case len(as) == 0 && at >= 0:
		root.Content = slices.Delete(root.Content, at, at+2)
	case len(as) == 0:
	default:
		var val yaml.Node
		if err := val.Encode(as); err != nil {
			return nil, err
		}
		if at >= 0 {
			root.Content[at+1] = &val
		} else {
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "accounts"}, &val)
		}
	}
	if !strings.Contains(doc.HeadComment, accountsMarker) {
		note := accountsNote
		if doc.HeadComment != "" {
			note += "\n\n" + doc.HeadComment
		}
		doc.HeadComment = note
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, fmt.Errorf("write the accounts: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
