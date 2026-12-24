package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/D1ssolve/wtui/internal/launcher"
)

type OpenConfig struct {
	Tools []OpenTool        `yaml:"tools"`
	Keys  map[string]string `yaml:"keys"`
}

type OpenTool struct {
	ID      string   `yaml:"id"`
	Name    string   `yaml:"name"`
	Command string   `yaml:"command"`
	Args    []string `yaml:"args"`
	Mode    string   `yaml:"mode"`
}

const dirPlaceholder = "{dir}"

var openIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Check shapes before typed decoding drops null tools or converts numeric pins to strings.
func (o *OpenConfig) UnmarshalYAML(node *yaml.Node) error {
	for _, field := range mappingPairs(node, "open") {
		value := resolve(field.value)
		switch field.name {
		case "keys":
			for _, pin := range mappingPairs(value, "open.keys") {
				key := resolve(pin.value)
				if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
					return fmt.Errorf("open.keys.%s: expected a string (quote digits): %w", pin.name, launcher.ErrInvalidKey)
				}
			}
		case "tools":
			if value.Kind != yaml.SequenceNode {
				return fmt.Errorf("open.tools: expected a list")
			}
			for i, item := range value.Content {
				if resolve(item).Kind != yaml.MappingNode {
					return fmt.Errorf("open.tools[%d]: id, name and command are required", i)
				}
				for _, attr := range mappingPairs(item, fmt.Sprintf("open.tools[%d]", i)) {
					if attr.name == "args" && resolve(attr.value).Kind != yaml.SequenceNode {
						return fmt.Errorf("open.tools[%d].args: expected a list", i)
					}
				}
			}
		}
	}
	type plain OpenConfig
	return node.Decode((*plain)(o))
}

func (c *Config) effectiveOpen() error {
	if c.Open == nil {
		c.Open = &OpenConfig{}
	}
	o := c.Open
	seen := map[string]int{}
	for i := range o.Tools {
		t := &o.Tools[i]
		path := fmt.Sprintf("open.tools[%d]", i)
		t.ID, t.Name, t.Command = strings.TrimSpace(t.ID), strings.TrimSpace(t.Name), strings.TrimSpace(t.Command)
		t.Mode = strings.ToLower(strings.TrimSpace(t.Mode))
		for _, f := range []struct{ key, value string }{{"id", t.ID}, {"name", t.Name}, {"command", t.Command}} {
			if f.value == "" {
				return fmt.Errorf("config: %s.%s: required", path, f.key)
			}
		}
		if !openIDPattern.MatchString(t.ID) {
			return fmt.Errorf("config: %s.id: %q must be lowercase letters, digits and dashes, starting with a letter or digit", path, t.ID)
		}
		if t.ID == "editor" {
			return fmt.Errorf("config: %s.id: %q is reserved for the configured editor: %w", path, t.ID, launcher.ErrDuplicateID)
		}
		if first, ok := seen[t.ID]; ok {
			return fmt.Errorf("config: %s.id: %q repeats open.tools[%d].id: %w", path, t.ID, first, launcher.ErrDuplicateID)
		}
		seen[t.ID] = i
		if t.Args == nil {
			t.Args = []string{dirPlaceholder}
		}
		if t.Mode == "" {
			t.Mode = string(launcher.Detach)
		}
		if t.Mode != string(launcher.Detach) && t.Mode != string(launcher.Foreground) {
			return fmt.Errorf("config: %s.mode: expected detach or foreground, got %q", path, t.Mode)
		}
	}

	ids := make([]string, 0, len(o.Keys))
	for id := range o.Keys {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	owner := map[string]string{}
	for _, id := range ids {
		key := o.Keys[id]
		switch {
		case slices.Contains(launcher.ReservedMenuKeys, key):
			return fmt.Errorf("config: open.keys.%s: %q is used by the menu itself: %w", id, key, launcher.ErrReservedKey)
		case len(key) != 1 || !strings.Contains(launcher.KeyAlphabet, key):
			return fmt.Errorf("config: open.keys.%s: %q must be one lowercase letter or digit: %w", id, key, launcher.ErrInvalidKey)
		}
		if other, ok := owner[key]; ok {
			return fmt.Errorf("config: open.keys: %q is pinned to both %s and %s: %w", key, other, id, launcher.ErrDuplicatePin)
		}
		owner[key] = id
	}
	return nil
}

// Launchers returns catalog with every open.tools entry applied: a tool whose id matches a
// catalog entry replaces it in place, the others follow in config order. pins is open.keys.
func (o *OpenConfig) Launchers(catalog []launcher.Entry) (entries []launcher.Entry, pins map[string]string) {
	entries = slices.Clone(catalog)
	for _, tool := range o.Tools {
		entry := tool.entry()
		if i := slices.IndexFunc(entries, func(e launcher.Entry) bool { return e.ID == tool.ID }); i >= 0 {
			entries[i] = entry
		} else {
			entries = append(entries, entry)
		}
	}
	return entries, o.Keys
}

func (t OpenTool) entry() launcher.Entry {
	return launcher.Entry{
		ID: t.ID, Name: t.Name, Kind: launcher.KindTool, Commands: []string{t.Command},
		Open: func(target launcher.Target, found launcher.Found) launcher.Proc {
			name := found.Path
			if name == "" {
				name = t.Command
			}
			args := make([]string, len(t.Args))
			for i, arg := range t.Args {
				args[i] = strings.ReplaceAll(arg, dirPlaceholder, target.Dir)
			}
			return launcher.Proc{Name: name, Args: args, Dir: target.Dir, Mode: launcher.Mode(t.Mode)}
		},
	}
}
