package config

import (
	"errors"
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

var (
	errOpenMapping = errors.New("expected a mapping")
	errOpenList    = errors.New("expected a list")
	errOpenString  = errors.New("expected a string")
)

type openFieldError struct {
	Path string
	Err  error
}

func (e *openFieldError) Error() string { return e.Path + ": " + e.Err.Error() }
func (e *openFieldError) Unwrap() error { return e.Err }

func openMapping(node *yaml.Node, path string) ([]keyPair, error) {
	node = resolve(node)
	// A launcher ID may have only one pin, even across merge sources.
	pairs, ok := collectPairs(node, path, map[*yaml.Node]bool{}, path == "open.keys")
	if !ok {
		err := errOpenMapping
		if node.Kind == yaml.MappingNode && node.ShortTag() == "!!map" {
			err = fmt.Errorf("merge (<<): %w or a list of mappings", err)
		}
		return nil, &openFieldError{path, err}
	}
	return pairs, nil
}

// Check shapes before typed decoding drops null entries or converts numbers to strings.
func (o *OpenConfig) UnmarshalYAML(node *yaml.Node) error {
	fields, err := openMapping(node, "open")
	if err != nil {
		return err
	}
	for _, field := range fields {
		value := resolve(field.value)
		switch field.name {
		case "keys":
			pins, err := openMapping(value, "open.keys")
			if err != nil {
				return err
			}
			seen := make(map[string]bool, len(pins))
			for _, pin := range pins {
				if seen[pin.name] {
					return &openFieldError{joinKey("open.keys", pin.name), launcher.ErrDuplicateID}
				}
				seen[pin.name] = true
				if !openString(pin.value) {
					return &openFieldError{joinKey("open.keys", pin.name), fmt.Errorf("expected a string (quote digits): %w", launcher.ErrInvalidKey)}
				}
			}
		case "tools":
			if !isSequence(value) {
				return &openFieldError{"open.tools", errOpenList}
			}
			for i, item := range value.Content {
				if err := checkOpenTool(item, fmt.Sprintf("open.tools[%d]", i)); err != nil {
					return err
				}
			}
		}
	}
	type plain OpenConfig
	return node.Decode((*plain)(o))
}

func checkOpenTool(node *yaml.Node, path string) error {
	attrs, err := openMapping(node, path)
	if err != nil {
		return err
	}
	for _, attr := range attrs {
		field := joinKey(path, attr.name)
		if attr.name != "args" {
			if !openString(attr.value) {
				return &openFieldError{field, errOpenString}
			}
			continue
		}
		args := resolve(attr.value)
		if !isSequence(args) {
			return &openFieldError{field, errOpenList}
		}
		for i, arg := range args.Content {
			if !openString(arg) {
				return &openFieldError{fmt.Sprintf("%s[%d]", field, i), errOpenString}
			}
		}
	}
	return nil
}

func openString(node *yaml.Node) bool {
	node = resolve(node)
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str"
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
