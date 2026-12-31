package config

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// paoNote is put once at the top of pao.yaml when pao first rewrites one of its
// keys, so whoever reads the file knows what is theirs. pao rewrites the
// accounts: key (ADR-0133 point 6), the tags:, gate: and secrets: keys
// (ADR-0137 point 8), the mcp_upstreams: key (ADR-0138 point 1) and every
// other key but OperatorKeys (ADR-0137 point 8), each as a YAML node edit that
// keeps every other key and comment.
const (
	paoMarker = "pao rewrites the keys of this file other than hosts:, listen: and mcp_bindable:"
	paoNote   = "# " + paoMarker + ", when they are changed\n# through its management surfaces; everything else, comments included, is left as written."

	// earlierPaoNote is the note pao put while it rewrote only accounts:,
	// tags:, gate:, secrets: and mcp_upstreams:. It is replaced by paoNote
	// rather than kept beside it.
	earlierPaoNote = "# pao rewrites only the accounts:, tags:, gate:, secrets: and mcp_upstreams: keys of this file, when they are changed\n# through its management surfaces; everything else, comments included, is left as written."

	// prevPaoNote is the note pao put before it rewrote mcp_upstreams:
	// (ADR-0138). It is replaced by paoNote rather than kept beside it.
	prevPaoNote = "# pao rewrites only the accounts:, tags:, gate: and secrets: keys of this file, when they are changed\n# through its management surfaces; everything else, comments included, is left as written."

	// oldPaoNote is the note an earlier pao put, when it rewrote accounts:
	// alone. It is replaced by paoNote rather than kept beside it.
	oldPaoNote = "# pao rewrites only the accounts: key of this file, when accounts are changed\n# in its management UI; everything else, comments included, is left as written."
)

// The keys of pao.yaml pao rewrites with an editor of their own.
const (
	KeyAccounts = "accounts"
	KeyTags     = "tags"
	KeyGate     = "gate"
	KeySecrets  = "secrets"
)

// RewrittenKeys are the keys of pao.yaml pao may rewrite, sorted: those with
// an editor of their own and SettingKeys. OperatorKeys are never among them.
var RewrittenKeys = rewrittenKeys()

func rewrittenKeys() []string {
	out := append([]string{KeyAccounts, KeyGate, KeyMCPUpstreams, KeySecrets, KeyTags}, SettingKeys...)
	slices.Sort(out)
	return slices.Compact(out)
}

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

// keyIn is the value of a top-level key of a pao.yaml as written, nil when the
// key is not there.
func keyIn(b []byte, key string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	root, err := rootOf(&doc)
	if err != nil {
		return nil, err
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1], nil
		}
	}
	return nil, nil
}

// accountsIn reads the accounts: key of a pao.yaml as written, before any path
// is resolved.
func accountsIn(b []byte) ([]Account, error) {
	n, err := keyIn(b, KeyAccounts)
	if err != nil || n == nil {
		return nil, err
	}
	var as []Account
	if err := n.Decode(&as); err != nil {
		return nil, err
	}
	return as, nil
}

// withAccounts is b with its accounts: key replaced by as and the rest kept: the
// other keys, their order and their comments. The key is removed when as is
// empty. A note saying so is added at the top once.
func withAccounts(b []byte, as []Account) ([]byte, error) {
	if len(as) == 0 {
		return withKey(b, KeyAccounts, nil)
	}
	var val yaml.Node
	if err := val.Encode(as); err != nil {
		return nil, err
	}
	return withKey(b, KeyAccounts, &val)
}

// withKey is b with its top-level key replaced by val and the rest kept: the
// other keys, their order and their comments. The key is removed when val is
// nil, and added at the end when it was not there. A note saying what pao
// rewrites is added at the top once.
func withKey(b []byte, key string, val *yaml.Node) ([]byte, error) {
	if !slices.Contains(RewrittenKeys, key) {
		return nil, fmt.Errorf("pao does not rewrite the %s: key of pao.yaml; it is the operator's", key)
	}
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
		if root.Content[i].Value == key {
			at = i
			break
		}
	}
	switch {
	case val == nil && at >= 0:
		root.Content = slices.Delete(root.Content, at, at+2)
	case val == nil:
	case at >= 0:
		root.Content[at+1] = val
	default:
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, val)
	}
	if !strings.Contains(doc.HeadComment, paoMarker) {
		head := strings.Replace(doc.HeadComment, oldPaoNote, "", 1)
		head = strings.Replace(head, earlierPaoNote, "", 1)
		head = strings.TrimSpace(strings.Replace(head, prevPaoNote, "", 1))
		note := paoNote
		if head != "" {
			note += "\n\n" + head
		}
		doc.HeadComment = note
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, fmt.Errorf("write the %s: key: %w", key, err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// withEntry is b with one entry of a top-level key set to def, or removed when
// def is nil: under a mapping key (tags:) the entry of that name, under a
// sequence key (secrets:) the item whose name: is name. path names mapping
// keys to descend first, so gate: groups: <name> is withEntry(b, "gate",
// []string{"groups"}, name, def). The rest of the key is kept as written.
func withEntry(b []byte, key string, path []string, name string, def any, list bool) ([]byte, error) {
	cur, err := keyIn(b, key)
	if err != nil {
		return nil, err
	}
	var val *yaml.Node
	if def != nil {
		val = &yaml.Node{}
		if err := val.Encode(def); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", key, name, err)
		}
	}
	top := cur
	if top == nil {
		top = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	emptyToMap(top)
	parent := top
	for _, p := range path {
		emptyToMap(parent)
		if parent.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: %s is not a mapping", key, p)
		}
		var next *yaml.Node
		for i := 0; i+1 < len(parent.Content); i += 2 {
			if parent.Content[i].Value == p {
				next = parent.Content[i+1]
			}
		}
		if next == nil {
			next = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p}, next)
		}
		parent = next
	}
	emptyToMap(parent)
	if list {
		if parent.Kind == yaml.MappingNode && len(parent.Content) == 0 {
			parent.Kind, parent.Tag = yaml.SequenceNode, "!!seq"
		}
		if parent.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%s: is not a list", key)
		}
		if val != nil && entryName(val) != name {
			return nil, fmt.Errorf("%s: the entry for %q must have name: %s", key, name, name)
		}
		at := slices.IndexFunc(parent.Content, func(n *yaml.Node) bool { return entryName(n) == name })
		switch {
		case val == nil && at < 0:
			return nil, fmt.Errorf("%s: no entry %q", key, name)
		case val == nil:
			parent.Content = slices.Delete(parent.Content, at, at+1)
		case at >= 0:
			parent.Content[at] = val
		default:
			parent.Content = append(parent.Content, val)
		}
	} else {
		if parent.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: is not a mapping", key)
		}
		at := -1
		for i := 0; i+1 < len(parent.Content); i += 2 {
			if parent.Content[i].Value == name {
				at = i
			}
		}
		switch {
		case val == nil && at < 0:
			return nil, fmt.Errorf("%s: no entry %q", strings.Join(append([]string{key}, path...), "."), name)
		case val == nil:
			parent.Content = slices.Delete(parent.Content, at, at+2)
		case at >= 0:
			parent.Content[at+1] = val
		default:
			parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, val)
		}
	}
	if len(top.Content) == 0 {
		top = nil
	}
	return withKey(b, key, top)
}

// emptyToMap makes a key written with no value (a null) an empty mapping, so an
// entry can be put under it.
func emptyToMap(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		n.Kind, n.Tag, n.Value = yaml.MappingNode, "!!map", ""
	}
}

// entryName is the name: of a list item, empty when it has none.
func entryName(n *yaml.Node) string {
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "name" {
			return n.Content[i+1].Value
		}
	}
	return ""
}

// changedKeys are the top-level keys of pao.yaml whose value differs between a
// and b, sorted, each with its value as YAML text before and after (empty for a
// key not there).
func changedKeys(a, b []byte) ([]Changed, error) {
	ka, err := topKeys(a)
	if err != nil {
		return nil, err
	}
	kb, err := topKeys(b)
	if err != nil {
		return nil, err
	}
	var names []string
	for k := range ka {
		names = append(names, k)
	}
	for k := range kb {
		if _, ok := ka[k]; !ok {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	var out []Changed
	for _, k := range names {
		if ka[k] != kb[k] {
			out = append(out, Changed{Where: "pao.yaml " + k + ":", Key: k, Before: ka[k], After: kb[k]})
		}
	}
	return out, nil
}

// topKeys are the top-level keys of a pao.yaml, each with its value as YAML
// text, comments left out so a comment alone is no change.
func topKeys(b []byte) (map[string]string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	root, err := rootOf(&doc)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		var v any
		if err := root.Content[i+1].Decode(&v); err != nil {
			return nil, err
		}
		txt, err := yaml.Marshal(v)
		if err != nil {
			return nil, err
		}
		out[root.Content[i].Value] = string(txt)
	}
	return out, nil
}
