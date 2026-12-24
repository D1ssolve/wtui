package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/launcher"
)

func loadEffective(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	cfg, err := Load(writeTempConfig(t, yaml))
	if err != nil {
		return nil, err
	}
	return cfg.Effective()
}

func TestOpenConfig_InvalidBlock_FailsWithKeyPath(t *testing.T) {
	const tool = "    - {id: zed, name: Zed, command: zed}\n"
	for _, tc := range []struct {
		name, yaml, path string
		sentinel         error
	}{
		{"missing id", "open:\n  tools:\n" + tool + "    - {name: Vim, command: vim}\n", "open.tools[1].id", nil},
		{"missing name", "open:\n  tools:\n" + tool + "    - {id: vim, command: vim}\n", "open.tools[1].name", nil},
		{"missing command", "open:\n  tools:\n" + tool + "    - {id: vim, name: Vim}\n", "open.tools[1].command", nil},
		{"repeated id", "open:\n  tools:\n" + tool + "    - {id: vim, name: Vim, command: vim}\n    - {id: zed, name: Zed 2, command: zed}\n", "open.tools[2].id", launcher.ErrDuplicateID},
		{"bad id format", "open:\n  tools:\n    - {id: My_Vim, name: Vim, command: vim}\n", "open.tools[0].id", nil},
		{"reserved editor", "editor: nvim\nopen:\n  tools:\n" + tool + "    - {id: editor, name: Other, command: other}\n", "open.tools[1].id", launcher.ErrDuplicateID},
		{"bare item", "open:\n  tools:\n" + tool + "    -\n", "open.tools[1]", nil},
		{"empty mapping", "open: {tools: [{}]}", "open.tools[0].id", nil},
		{"null item", "open: {tools: [null, {id: one, name: One, command: one}]}", "open.tools[0]", nil},
		{"scalar args", "open: {tools: [{id: one, name: One, command: one, args: bad}]}", "open.tools[0].args", nil},
		{"numeric pin", "open: {keys: {zed: 1}}", "open.keys.zed", launcher.ErrInvalidKey},
		{"list pin", "open: {keys: {zed: [z]}}", "open.keys.zed", launcher.ErrInvalidKey},
		{"aliased null pin", "x-pin: &pin null\nopen: {keys: {zed: *pin}}", "open.keys.zed", launcher.ErrInvalidKey},
		{"bad mode", "open:\n  tools:\n    - {id: vim, name: Vim, command: vim, mode: background}\n", "open.tools[0].mode", nil},
		{"uppercase pin", "open:\n  keys: {zed: Z}\n", "open.keys.zed", launcher.ErrInvalidKey},
		{"multi-char pin", "open:\n  keys: {zed: ze}\n", "open.keys.zed", launcher.ErrInvalidKey},
		{"reserved pin", "open:\n  keys: {zed: esc}\n", "open.keys.zed", launcher.ErrReservedKey},
		{"repeated pin", "open:\n  keys: {cursor: c, claude: c}\n", "open.keys", launcher.ErrDuplicatePin},
		{"unknown tool key", "open:\n  tools:\n    - {id: vim, name: Vim, cmd: vim}\n", "cmd", nil},
		{"unknown block key", "open:\n  pins: {zed: z}\n", "pins", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadEffective(t, tc.yaml)
			if err == nil || !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("err = %v, want key path %q", err, tc.path)
			}
			if tc.sentinel != nil && !errors.Is(err, tc.sentinel) {
				t.Fatalf("err = %v, want errors.Is %v", err, tc.sentinel)
			}
		})
	}
}

func TestOpenConfig_MalformedField(t *testing.T) {
	const tools = "open: {tools: [{id: one, name: One, command: one}, "
	const tool = tools + "{id: two, name: Two, command: two, "
	for _, tc := range []struct {
		path, template string
		want           error
		invalid        []string
	}{
		{"open", "open: %s", errOpenMapping, []string{"wrong", "[wrong]", "null"}},
		{"open.keys", "open: {keys: %s}", errOpenMapping, []string{"wrong", "[{zed: z}]", "null"}},
		{"open.keys.zed", "open: {keys: {zed: %s}}", launcher.ErrInvalidKey, []string{"1", "[z]", "{key: z}", "null"}},
		{"open.tools", "open: {tools: %s}", errOpenList, []string{"wrong", "{}", "null"}},
		{"open.tools[1]", tools + "%s]}", errOpenMapping, []string{"wrong", "[]", "null"}},
		{"open.tools[1].id", tools + "{id: %s, name: Two, command: two}]}", errOpenString, []string{"2", "[two]", "{}", "null"}},
		{"open.tools[1].name", tools + "{id: two, name: %s, command: two}]}", errOpenString, []string{"true", "[Two]", "{}", "null"}},
		{"open.tools[1].command", tools + "{id: two, name: Two, command: %s}]}", errOpenString, []string{"2", "[two, --new-window]", "{}", "null"}},
		{"open.tools[1].mode", tool + "mode: %s}]}", errOpenString, []string{"false", "[detach]", "{}", "null"}},
		{"open.tools[1].args", tool + "args: %s}]}", errOpenList, []string{"wrong", "{}", "null"}},
		{"open.tools[1].args[1]", tool + "args: [--flag, %s]}]}", errOpenString, []string{"true", "[wrong]", "{}", "null"}},
		{"open", "open: {<<: %s}", errOpenMapping, []string{"other", "!!null {}"}},
		{"open.keys", "x-src: &s %s\nopen: {keys: {<<: *s}}", errOpenMapping, []string{"nope", "[{zed: z}]", "{<<: null}", "!!null {zed: z}"}},
		{"open.keys", "open: {keys: {<<: %s}}", errOpenMapping, []string{"[{zed: z}, null]", "!!null [{zed: z}]"}},
		{"open.tools[1]", tool + "<<: %s}]}", errOpenMapping, []string{"null", "[{}, nope]"}},
		{"open", "open: %s", errOpenMapping, []string{"!!null {}", "!!str {}"}},
		{"open.keys", "open: {keys: %s}", errOpenMapping, []string{"!!null {zed: z}"}},
		{"open.tools", "open: {tools: %s}", errOpenList, []string{"!!null []", "!!map []"}},
		{"open.tools[1]", tools + "%s]}", errOpenMapping, []string{"!!null {id: two, name: Two, command: two}"}},
		{"open.tools[1].args", tool + "args: %s}]}", errOpenList, []string{"!!null [--new]"}},
		{"open.tools[1].args", "x-src: &s %s\n" + tool + "<<: {args: *s}}]}", errOpenList, []string{"!!null []"}},
		{"open.tools[1].args[1]", tool + "args: [--flag, %s]}]}", errOpenString, []string{"!!null text"}},
		{"open.keys.zed", "open: {keys: {zed: %s}}", launcher.ErrInvalidKey, []string{"!!null z"}},
		{"open.keys.zed", "open: {keys: {zed: z, %s}}", launcher.ErrDuplicateID, []string{"zed: x", "zed: z", "!!binary emVk: x"}},
		{"open.keys.zed", "x-id: &id zed\nopen: {keys: {zed: %s, *id : x}}", launcher.ErrDuplicateID, []string{"z", "esc"}},
		{"open.keys.vim", "x-base: &base {vim: v}\nopen: {keys: {<<: %s}}", launcher.ErrDuplicateID, []string{"*base, vim: x", "[*base, {vim: x}]", "{<<: *base, vim: x}"}},
	} {
		for _, value := range tc.invalid {
			t.Run(tc.path+"/"+value, func(t *testing.T) {
				_, err := Load(writeTempConfig(t, fmt.Sprintf(tc.template, value)))
				var field *openFieldError
				if !errors.As(err, &field) || field.Path != tc.path || !errors.Is(err, tc.want) {
					t.Fatalf("Load() = %v, want path %q wrapping %v", err, tc.path, tc.want)
				}
			})
		}
	}
}

func TestOpenConfig_QuotedDigitPin(t *testing.T) {
	cfg, err := loadEffective(t, `open: {keys: {editor: "1"}}`)
	if err != nil || cfg.Open.Keys["editor"] != "1" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestOpenConfig_RepeatedPin_NamesBothIDs(t *testing.T) {
	_, err := loadEffective(t, "open:\n  keys: {cursor: c, claude: c}\n")
	if err == nil || !strings.Contains(err.Error(), "cursor") || !strings.Contains(err.Error(), "claude") {
		t.Fatalf("err = %v, want both ids", err)
	}
}

func TestOpenConfig_Defaults(t *testing.T) {
	cfg, err := loadEffective(t, "open:\n  tools:\n    - {id: vim, name: Vim, command: vim}\n    - {id: htop, name: htop, command: htop, args: [], mode: Foreground}\n  keys: {rider: r, not-installed: x}\n")
	if err != nil {
		t.Fatal(err)
	}
	vim, htop := cfg.Open.Tools[0], cfg.Open.Tools[1]
	if !slices.Equal(vim.Args, []string{"{dir}"}) || vim.Mode != "detach" {
		t.Fatalf("vim = %+v, want args [{dir}] mode detach", vim)
	}
	if htop.Args == nil || len(htop.Args) != 0 || htop.Mode != "foreground" {
		t.Fatalf("htop = %+v, want empty args mode foreground", htop)
	}
	if cfg.Open.Keys["not-installed"] != "x" {
		t.Fatalf("keys = %v", cfg.Open.Keys)
	}
}

func TestOpenConfig_Omitted_LaunchersIsCatalog(t *testing.T) {
	cfg, err := loadEffective(t, "")
	if err != nil {
		t.Fatal(err)
	}
	catalog := launcher.Catalog()
	entries, pins := cfg.Open.Launchers(catalog)
	if len(entries) != len(catalog) || pins != nil {
		t.Fatalf("entries = %d, pins = %v", len(entries), pins)
	}
}

func TestOpenConfig_Launchers_OverrideInPlaceAndAppend(t *testing.T) {
	cfg, err := loadEffective(t, "open:\n  tools:\n    - {id: nvim-term, name: Neovim, command: ghostty, args: [-e, nvim, \"{dir}\"]}\n    - {id: zed, name: Zed Preview, command: zed-preview, args: [\"--dir={dir}\"], mode: foreground}\n  keys: {nvim-term: n}\n")
	if err != nil {
		t.Fatal(err)
	}
	catalog := launcher.Catalog()
	zedAt := slices.IndexFunc(catalog, func(e launcher.Entry) bool { return e.ID == "zed" })
	entries, pins := cfg.Open.Launchers(catalog)

	if len(entries) != len(catalog)+1 || entries[len(entries)-1].ID != "nvim-term" {
		t.Fatalf("entries = %d, last = %q", len(entries), entries[len(entries)-1].ID)
	}
	if catalog[zedAt].Name != "Zed" {
		t.Fatalf("catalog mutated: %+v", catalog[zedAt])
	}
	target := launcher.Target{Dir: "/tasks/T-1"}
	zed := entries[zedAt]
	if zed.ID != "zed" || !slices.Equal(zed.Commands, []string{"zed-preview"}) || zed.MacApps != nil {
		t.Fatalf("zed = %+v", zed)
	}
	got := launcher.BuildProc("darwin", zed, launcher.Found{ID: "zed", Path: "/usr/local/bin/zed-preview", Via: "path"}, target)
	want := launcher.Proc{Name: "/usr/local/bin/zed-preview", Args: []string{"--dir=/tasks/T-1"}, Dir: "/tasks/T-1", Mode: launcher.Foreground}
	if got.Name != want.Name || !slices.Equal(got.Args, want.Args) || got.Dir != want.Dir || got.Mode != want.Mode {
		t.Fatalf("zed proc = %+v, want %+v", got, want)
	}
	nvim := launcher.BuildProc("linux", entries[len(entries)-1], launcher.Found{}, target)
	if nvim.Name != "ghostty" || !slices.Equal(nvim.Args, []string{"-e", "nvim", "/tasks/T-1"}) || nvim.Mode != launcher.Detach {
		t.Fatalf("nvim proc = %+v", nvim)
	}
	if pins["nvim-term"] != "n" {
		t.Fatalf("pins = %v", pins)
	}
}

func TestOpenConfig_DocumentedExamples_Load(t *testing.T) {
	doc, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "\n### Opening Tasks\n")
	if !ok {
		t.Fatal("docs/configuration.md has no Opening Tasks section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(section, -1)
	if len(blocks) != 2 {
		t.Fatalf("yaml blocks = %d, want 2", len(blocks))
	}
	for _, block := range blocks {
		cfg, err := loadEffective(t, block[1])
		if err != nil {
			t.Fatalf("documented example:\n%s\nerr = %v", block[1], err)
		}
		if len(cfg.Open.Tools) == 0 {
			t.Fatalf("documented example has no tools:\n%s", block[1])
		}
	}
}
