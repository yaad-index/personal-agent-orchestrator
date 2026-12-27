package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// decodeEdit accepts exactly one mapping and refuses unknown fields before
// any part of a candidate is changed.
func decodeEdit(edit Edit, text string, dst any) error {
	if _, err := definition(edit, text); err != nil {
		return err
	}
	if edit == Remove {
		return nil
	}
	return decodeStrict("definition", []byte(text), dst)
}

// EditAccount replaces one entire account. Decode the original accounts
// before path resolution so unchanged credential paths stay relative.
func EditAccount(edit Edit, name, text string) Change {
	return AccountsChange(func(accounts []Account) ([]Account, error) {
		i := slices.IndexFunc(accounts, func(a Account) bool { return a.Name == name })
		if err := edit.check(name, i >= 0); err != nil {
			return nil, err
		}
		var a Account
		if err := decodeEdit(edit, text, &a); err != nil {
			return nil, err
		}
		if edit == Remove {
			return slices.Delete(accounts, i, i+1), nil
		}
		if a.Name != "" && a.Name != name {
			return nil, errors.New("account name does not match")
		}
		a.Name = name
		if i < 0 {
			return append(accounts, a), nil
		}
		accounts[i] = a
		return accounts, nil
	})
}

// EditChannel addresses a channel by its owner and local name. Neither
// ownership nor a channel's numeric identity can move in a replacement.
func EditChannel(edit Edit, ref, text string) Change {
	person, name, _ := strings.Cut(ref, "/")
	return PersonChange(person, func(p *Person) error {
		if name == "" || strings.Contains(name, "/") {
			return errors.New("use person/channel as the name")
		}
		i := slices.IndexFunc(p.Channels, func(c Channel) bool { return c.Name == name })
		if err := edit.check(ref, i >= 0); err != nil {
			return err
		}
		var c Channel
		if err := decodeEdit(edit, text, &c); err != nil {
			return err
		}
		if edit == Remove {
			p.Channels = slices.Delete(p.Channels, i, i+1)
			return nil
		}
		if (c.Owner != "" && c.Owner != person) || (c.Name != "" && c.Name != name) {
			return errors.New("channel owner or name does not match")
		}
		c.Owner, c.Name = person, name
		if i < 0 {
			p.Channels = append(p.Channels, c)
			return nil
		}
		if c.ID != p.Channels[i].ID {
			return errors.New("a channel's id cannot change")
		}
		p.Channels[i] = c
		return nil
	})
}

// EditRoutes replaces a person's routes as a unit. An empty mapping clears them.
func EditRoutes(edit Edit, name, text string) Change {
	return PersonChange(name, func(p *Person) error {
		var routes Routes
		if err := decodeEdit(edit, text, &routes); err != nil {
			return err
		}
		p.Routes = routes
		return nil
	})
}

// EditPerson patches only named settings in the person's index. Attachments
// and remembered allows are outside this tool's input.
func EditPerson(edit Edit, name, text string) Change {
	return Change{fn: func(m *model) error {
		if !personNamePattern.MatchString(name) {
			return fmt.Errorf("invalid person name %q", name)
		}
		p, exists := m.people[name]
		if edit != Create && edit != Replace {
			return errors.New("only creation and editing are supported")
		}
		if err := edit.check(name, exists); err != nil {
			return err
		}
		var fields struct {
			Operator    *bool              `yaml:"operator"`
			Handles     *map[string]string `yaml:"handles"`
			Tags        *[]string          `yaml:"tags"`
			BaseChannel *string            `yaml:"base_channel"`
			Skills      *string            `yaml:"skills"`
		}
		if err := decodeEdit(edit, text, &fields); err != nil {
			return err
		}
		if !exists {
			p = &Person{Name: name}
			m.people[name] = p
		}
		if fields.Operator != nil {
			p.Operator = *fields.Operator
		}
		if fields.Handles != nil {
			p.Handles = *fields.Handles
		}
		if fields.Tags != nil {
			p.Tags = *fields.Tags
		}
		if fields.BaseChannel != nil {
			p.BaseChannel = *fields.BaseChannel
		}
		if fields.Skills != nil {
			p.Skills = *fields.Skills
		}
		return nil
	}}
}
