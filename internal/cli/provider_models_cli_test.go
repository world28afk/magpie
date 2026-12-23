package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// magpie provider models <id> +m adds a model to those exposed and -m takes
// one out, keeping the rest; the whole-list form still replaces the list,
// and says it did and how many there were before (MOMO on Discord: 35
// exposed became 8 with nothing said).
func TestProviderModelsAddsRemovesAndSaysWhatItReplaced(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil
	if err := provider.Save(provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"m1", "m2", "m3"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.LivePath("og")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.LivePath("og"), []byte(`{"models":[{"id":"m1"},{"id":"m2"},{"id":"m3"},{"id":"deepseek-flash"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	run := func(args ...string) (string, error) {
		return stdoutOf(t, func() error { return providerCmd(append([]string{"provider", "models", "og"}, args...)) })
	}
	picks := func() []string { return mustFind(t, "og").Models }

	out, err := run("+deepseek-flash")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"m1", "m2", "m3", "deepseek-flash"}; !slices.Equal(picks(), want) {
		t.Fatalf("+deepseek-flash left %v; want %v", picks(), want)
	}
	if !strings.Contains(out, "3 → 4") || !strings.Contains(out, "deepseek-flash") {
		t.Errorf("+ said %q; want 3 → 4 and the model added", out)
	}
	// its provider/model id is taken too, and -m takes one out
	if _, err := run("-og/m2", "+m2"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("-m2"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"m1", "m3", "deepseek-flash"}; !slices.Equal(picks(), want) {
		t.Fatalf("-m2 left %v; want %v", picks(), want)
	}
	// taking out what isn't exposed, mixing the forms, or leaving none
	// is an error that changes nothing
	for _, args := range [][]string{{"-nope"}, {"m1", "+m2"}, {"-m1", "-m3", "-deepseek-flash"}} {
		if _, err := run(args...); err == nil {
			t.Errorf("%v was taken", args)
		}
		if want := []string{"m1", "m3", "deepseek-flash"}; !slices.Equal(picks(), want) {
			t.Fatalf("%v changed the picks to %v", args, picks())
		}
	}
	// the whole list replaces, as scripts already use it, and says so
	out, err = run("m1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(picks(), []string{"m1"}) {
		t.Fatalf("replace left %v", picks())
	}
	if !strings.Contains(out, "replaced: 3 → 1") || !strings.Contains(out, "+<model>") {
		t.Errorf("replace said %q; want 3 → 1 and how to add one instead", out)
	}
	// all gives the default back
	if _, err := run("all"); err != nil || picks() != nil {
		t.Fatalf("all left %v, %v", picks(), err)
	}
	// none serves none of them, kept for its balance (#1818); all gives
	// the vendor's list back, a pick just that one
	if _, err := run("none"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "og"); !p.ServesNone() || len(p.Exposed()) != 0 {
		t.Fatalf("none left %v noModels %v, exposing %d", p.Models, p.NoModels, len(p.Exposed()))
	}
	if _, err := run("all"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "og"); p.NoModels || len(p.Exposed()) != 4 {
		t.Fatalf("all after none: noModels %v, exposing %d", p.NoModels, len(p.Exposed()))
	}
	if _, err := run("none"); err != nil {
		t.Fatal(err)
	}
	if _, err := run("m3"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "og"); p.NoModels || !slices.Equal(p.Models, []string{"m3"}) {
		t.Fatalf("a pick after none: %v noModels %v", p.Models, p.NoModels)
	}
}

func TestProviderModelsWarnsWhenGroupMembersStopRouting(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		gone []string
	}{
		{"replace", []string{"models", "og", "gpt-6.1-sol"}, []string{"gpt-6-sol", "vendor/paid", "qwen/qwen3.8-27b:free"}},
		{"default list", []string{"models", "og", "gpt-6.1-sol"}, []string{"gpt-6-sol", "vendor/paid", "qwen/qwen3.8-27b:free", "unpicked"}},
		{"same count", []string{"models", "og", "gpt-6.1-sol", "vendor/paid", "qwen/qwen3.8-27b:free", "unpicked"}, []string{"gpt-6-sol"}},
		{"remove", []string{"models", "og", "-og/vendor/paid"}, []string{"vendor/paid"}},
		{"none", []string{"models", "og", "none"}, []string{"gpt-6.1-sol", "gpt-6-sol", "vendor/paid", "qwen/qwen3.8-27b:free"}},
		{"best", []string{"models", "og", "best"}, []string{"gpt-6-sol"}},
		{"free", []string{"models", "og", "free"}, []string{"gpt-6.1-sol", "gpt-6-sol", "vendor/paid"}},
		{"set", []string{"set", "og", "models=gpt-6.1-sol"}, []string{"gpt-6-sol", "vendor/paid", "qwen/qwen3.8-27b:free"}},
		{"all", []string{"models", "og", "all"}, nil},
		{"add", []string{"models", "og", "+unpicked"}, nil},
		{"unchanged", []string{"models", "og", "+vendor/paid"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			groupsHome(t)
			catalog.Changed = nil
			p := provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1",
				Models: []string{"gpt-6.1-sol", "gpt-6-sol", "vendor/paid", "qwen/qwen3.8-27b:free"}}
			if tc.name == "default list" {
				p.Models = nil
			}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(catalog.LivePath("og")), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(catalog.LivePath("og"), []byte(`{"models":[{"id":"gpt-6.1-sol"},{"id":"gpt-6-sol"},{"id":"vendor/paid"},{"id":"qwen/qwen3.8-27b:free"},{"id":"unpicked"}]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			catalog.Reset()
			t.Cleanup(catalog.Reset)
			members := []string{"og/gpt-6.1-sol", "og/gpt-6-sol", "og/vendor/paid", "og/qwen/qwen3.8-27b:free", "og/unpicked", "a/m"}
			for _, g := range []provider.Group{
				{ID: "primary", Name: "Primary", Members: members},
				{ID: "nested", Name: "Nested", Members: []string{"group/primary"}},
				{ID: "pattern", Name: "Pattern", Match: []string{"og/*"}},
				{ID: "unrelated", Name: "Unrelated", Members: []string{"a/m"}},
				{ID: "off", Name: "Off", Members: members, Off: members[:5]},
				{ID: "manual", Name: "Manual", Members: members, Routing: provider.Manual, Pick: "a/m"},
				{ID: "disabled", Name: "Disabled", Members: members},
			} {
				if err := provider.SaveGroup(g); err != nil {
					t.Fatal(err)
				}
			}
			if err := provider.SwitchGroup("disabled", false); err != nil {
				t.Fatal(err)
			}
			out, err := stdoutOf(t, func() error { return providerCmd(append([]string{"provider"}, tc.args...)) })
			if err != nil {
				t.Fatal(err)
			}
			var warnings []string
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "will stop being routed to") {
					warnings = append(warnings, line)
				}
			}
			if len(warnings) != len(tc.gone)*3 {
				t.Errorf("got %d routing warnings, want %d: %s", len(warnings), len(tc.gone)*3, out)
			}
			for _, model := range tc.gone {
				for _, group := range []string{"primary", "nested", "pattern"} {
					want := "og/" + model + " is a member of group group/" + group + " and will stop being routed to"
					if !strings.Contains(out, want) {
						t.Errorf("missing warning %q in %s", want, out)
					}
				}
			}
			g, _, ok := provider.FindGroup("group/primary")
			if !ok || !slices.Equal(g.Members, members) {
				t.Errorf("narrowing changed the stored group members: %v", g.Members)
			}
		})
	}
}

func TestProviderModelsWarnsBeforeFoundGroupDisappears(t *testing.T) {
	groupsHome(t)
	if _, members, ok := provider.FindGroup("group/auto-m"); !ok || len(members) != 2 {
		t.Fatalf("expected a found group routing to both providers, got %v, %v", members, ok)
	}
	out, err := stdoutOf(t, func() error {
		return providerCmd([]string{"provider", "models", "a", "only-a"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a/m is a member of group group/auto-m and will stop being routed to") {
		t.Errorf("missing warning for the found group: %s", out)
	}
	for _, g := range provider.Groups() {
		if g.ID == "auto-m" {
			t.Fatal("expected the found group to disappear after narrowing")
		}
	}
}

// magpie models and magpie provider <id> name the models a provider's list
// has that it doesn't expose, and why, so a group naming one ("no member
// ready (not served)") can be put right (MOMO on Discord: 35 exposed of 37,
// opencode-go/deepseek-flash not in magpie models).
func TestModelsSayWhatIsNotExposed(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil
	if err := provider.Save(provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.LivePath("og")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.LivePath("og"), []byte(`{"models":[{"id":"m1"},{"id":"m2"},{"id":"deepseek-flash"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	for name, f := range map[string]func() error{
		"models":   func() error { return models(nil) },
		"provider": func() error { return providerCmd([]string{"provider", "og"}) },
	} {
		out, err := stdoutOf(t, f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "deepseek-flash") || !strings.Contains(out, "not picked") || !strings.Contains(out, "magpie provider models og +<model>") {
			t.Errorf("%s said %q; want deepseek-flash named as not picked, and how to expose it", name, out)
		}
	}
	// with nothing left out, nothing is said
	if err := provider.Save(provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1"}); err != nil {
		t.Fatal(err)
	}
	if out, _ := stdoutOf(t, func() error { return models(nil) }); strings.Contains(out, "not exposed") {
		t.Errorf("with every model exposed, models said %q", out)
	}
}

// decodedModelJSON is the fields of `magpie models --json`'s rows a reader
// needs: the row is a provider.Entry, with provider and exposed added.
type decodedModelJSON struct {
	ID       string   `json:"id"`
	Model    string   `json:"model"`
	Name     string   `json:"name"`
	Efforts  []string `json:"efforts"`
	Provider string   `json:"provider"`
	Exposed  bool     `json:"exposed"`
}

// `magpie models --json` gives every model, including all of a provider's
// unexposed ones: the text output shortens those to "… N more" (a plugin
// reading that text lost every model past the cut), and each row carries the
// model's name, reasoning levels, provider and exposed flag.
func TestModelsJSONListsEveryUnexposedModel(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil
	if err := provider.Save(provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.LivePath("og")), 0o755); err != nil {
		t.Fatal(err)
	}
	listed := []string{`{"ID":"m1","Name":"M1","Efforts":["low"]}`}
	for i := 1; i <= 10; i++ {
		listed = append(listed, fmt.Sprintf(`{"ID":"hidden-%d","Name":"Hidden %d","Efforts":["low","high"]}`, i, i))
	}
	if err := os.WriteFile(catalog.LivePath("og"), []byte(`{"models":[`+strings.Join(listed, ",")+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)

	// The text output still shortens the ten unexposed models.
	text, err := stdoutOf(t, func() error { return models(nil) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "… 4 more") || strings.Contains(text, "hidden-10") {
		t.Fatalf("text output = %q; want the unexposed list shortened with hidden-10 left out", text)
	}

	out, err := stdoutOf(t, func() error { return models([]string{"--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	var rows []decodedModelJSON
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("--json is not a JSON array: %v\n%s", err, out)
	}
	byID := make(map[string]decodedModelJSON, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	exposed, ok := byID["og/m1"]
	if !ok || !exposed.Exposed || exposed.Provider != "og" || exposed.Name != "M1" || !slices.Equal(exposed.Efforts, []string{"low"}) {
		t.Errorf("og/m1 row = %+v (present %v); want exposed og, name M1, levels low", exposed, ok)
	}
	for i := 1; i <= 10; i++ {
		id := fmt.Sprintf("og/hidden-%d", i)
		row, ok := byID[id]
		if !ok {
			t.Errorf("--json has no row for %s; rows: %s", id, strings.Join(slices.Collect(maps.Keys(byID)), ", "))
			continue
		}
		if row.Exposed || row.Provider != "og" || row.Model != fmt.Sprintf("hidden-%d", i) ||
			row.Name != fmt.Sprintf("Hidden %d", i) || !slices.Equal(row.Efforts, []string{"low", "high"}) {
			t.Errorf("%s row = %+v; want unexposed og model with its name and levels", id, row)
		}
	}
	if strings.Contains(out, "more") || strings.Contains(out, "…") {
		t.Errorf("--json truncated the list: %s", out)
	}
}

// --json with no models at all is still one JSON document, and a bad
// catalog file is still an error rather than an empty list.
func TestModelsJSONEmptyAndUnreadableCatalog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("DSH_HOME", "")
	catalog.Changed = nil
	out, err := stdoutOf(t, func() error { return models([]string{"--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	var rows []decodedModelJSON
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 0 {
		t.Fatalf("--json with no models = %q (%v); want []", out, err)
	}

	if err := os.MkdirAll(filepath.Dir(provider.Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provider.Path(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := stdoutOf(t, func() error { return models([]string{"--json"}) }); !errors.Is(err, provider.ErrUnreadable) || out != "" {
		t.Fatalf("--json with an unreadable catalog returned %q, %v; want an empty output and ErrUnreadable", out, err)
	}
}

// A group's member its provider lists but doesn't expose says so, and how
// to expose it, in magpie groups and magpie group show <id>.
func TestGroupMemberNotExposedSaysHow(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil
	if err := provider.Save(provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.LivePath("og")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.LivePath("og"), []byte(`{"models":[{"id":"m1"},{"id":"deepseek-flash"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	if err := provider.SaveGroup(provider.Group{ID: "flash", Name: "Flash", Members: []string{"og/deepseek-flash"}}); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func() error{
		"groups":      groups,
		"group flash": func() error { return groupCmd([]string{"group", "show", "flash"}) },
	} {
		out, err := stdoutOf(t, f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "not exposed · magpie provider models og +deepseek-flash") {
			t.Errorf("%s said %q; want how to expose og/deepseek-flash", name, out)
		}
	}
}

// magpie provider models <id> best serves the newest of each family the
// vendor lists (Best in family, Steven on Discord); all gives the whole
// list back, and a pick or none clears it.
func TestProviderModelsBest(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil
	if err := provider.Save(provider.Provider{ID: "og", Name: "OG", Key: "k", Chat: "http://127.0.0.1:1/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.LivePath("og")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.LivePath("og"), []byte(`{"models":[{"id":"gpt-6.1-sol"},{"id":"gpt-6-astra"},{"id":"gpt-6-sol"},{"id":"gpt-6-luna"},{"id":"gpt-5.6-sol"},{"id":"gpt-5.6-terra"},{"id":"gpt-5.6-luna"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	run := func(args ...string) (string, error) {
		return stdoutOf(t, func() error { return providerCmd(append([]string{"provider", "models", "og"}, args...)) })
	}
	exposed := func() []string {
		var out []string
		for _, m := range mustFind(t, "og").Exposed() {
			out = append(out, m.ID)
		}
		return out
	}
	if _, err := run("best"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "og"); !p.BestInFamily || p.Models != nil || p.NoModels {
		t.Fatalf("best saved %v noModels %v best %v", p.Models, p.NoModels, p.BestInFamily)
	}
	if want := []string{"gpt-6.1-sol", "gpt-6-astra", "gpt-6-luna", "gpt-5.6-terra"}; !slices.Equal(exposed(), want) {
		t.Fatalf("best exposes %v, want %v", exposed(), want)
	}
	// the older ones are named as left out, and why
	out, err := stdoutOf(t, func() error { return providerCmd([]string{"provider", "og"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "gpt-5.6-sol") || !strings.Contains(out, "best in family") {
		t.Errorf("provider og said %q; want gpt-5.6-sol left out by best in family", out)
	}
	if _, err := run("all"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "og"); p.BestInFamily || len(p.Exposed()) != 7 {
		t.Fatalf("all after best: best %v exposing %d", p.BestInFamily, len(p.Exposed()))
	}
	for _, args := range [][]string{{"gpt-6-sol"}, {"none"}} {
		if _, err := run("best"); err != nil {
			t.Fatal(err)
		}
		if _, err := run(args...); err != nil {
			t.Fatal(err)
		}
		if p := mustFind(t, "og"); p.BestInFamily {
			t.Errorf("%v after best kept it", args)
		}
	}
}

// `magpie provider models <id> free` is the editor's Free only
// (niuniu_8964 on X): the models the list marks free, as it changes; the
// others are named as left out, and all, a pick or none turns it off.
func TestProviderModelsFree(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil
	if err := provider.Save(provider.Provider{ID: "or", Name: "OR", Key: "k", Chat: "http://127.0.0.1:1/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(catalog.LivePath("or")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.LivePath("or"), []byte(`{"models":[{"id":"qwen/qwen3.8-27b:free"},{"id":"openai/gpt-6"},{"id":"deepseek/deepseek-v4:free"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	run := func(args ...string) (string, error) {
		return stdoutOf(t, func() error { return providerCmd(append([]string{"provider", "models", "or"}, args...)) })
	}
	exposed := func() []string {
		var out []string
		for _, m := range mustFind(t, "or").Exposed() {
			out = append(out, m.ID)
		}
		return out
	}
	if _, err := run("free"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "or"); !p.FreeOnly || p.Models != nil || p.NoModels || p.BestInFamily {
		t.Fatalf("free saved %v noModels %v free %v", p.Models, p.NoModels, p.FreeOnly)
	}
	if want := []string{"qwen/qwen3.8-27b:free", "deepseek/deepseek-v4:free"}; !slices.Equal(exposed(), want) {
		t.Fatalf("free exposes %v, want %v", exposed(), want)
	}
	out, err := stdoutOf(t, func() error { return providerCmd([]string{"provider", "or"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "openai/gpt-6") || !strings.Contains(out, "free only") || !strings.Contains(out, "every "+provider.LiveFilterEvery) {
		t.Errorf("provider or said %q; want openai/gpt-6 left out by free only, and its list fetched every %s", out, provider.LiveFilterEvery)
	}
	if _, err := run("all"); err != nil {
		t.Fatal(err)
	}
	if p := mustFind(t, "or"); p.FreeOnly || len(p.Exposed()) != 3 {
		t.Fatalf("all after free: free %v exposing %d", p.FreeOnly, len(p.Exposed()))
	}
	for _, args := range [][]string{{"openai/gpt-6"}, {"none"}, {"best"}} {
		if _, err := run("free"); err != nil {
			t.Fatal(err)
		}
		if _, err := run(args...); err != nil {
			t.Fatal(err)
		}
		if p := mustFind(t, "or"); p.FreeOnly {
			t.Errorf("%v after free kept it", args)
		}
	}
}
