package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

func withConfig(cfg string) string {
	return `{"v":0,"name":"app","routes":[],"components":[],` + cfg + `}`
}

// "config" declares the app's tables, "config_file" the project's
// vuka.toml; both are kept as given.
func TestDecodeManifestConfig(t *testing.T) {
	m, err := host.DecodeManifest([]byte(withConfig(`"config_file":"/srv/app/vuka.toml","config":[
		{"section":"pay","fields":{"retries":"int","timeout":"duration","currency":"string","hosts":"[]string","limits":"map[string]int","smtp.host":"string"},
		 "defaults":{"retries":3,"timeout":"30s"},"from":"app.py:4"}]`)))
	if err != nil {
		t.Fatal(err)
	}
	if m.ConfigFile != "/srv/app/vuka.toml" || len(m.Config) != 1 {
		t.Fatalf("%+v", m)
	}
	s := m.Config[0]
	if s.Section != "pay" || s.Fields["timeout"] != "duration" || s.Defaults["retries"] != float64(3) || s.From != "app.py:4" {
		t.Fatalf("%+v", s)
	}
	if m, err := host.DecodeManifest([]byte(withConfig(`"css":"a.css"`))); err != nil || m.Config != nil || m.ConfigFile != "" {
		t.Fatalf("no config: %+v, %v", m, err)
	}
}

func TestDecodeManifestConfigErrors(t *testing.T) {
	for _, tc := range []struct{ cfg, want string }{
		{`"config":[{"section":"","fields":{}}]`, `config[0]: section "": a table's name is a dotted key`},
		{`"config":[{"section":"pay..x","fields":{}}]`, `section "pay..x"`},
		{`"config":[{"section":"pay","fields":{"n":"integer"}}]`, `config[0] (pay): field n: kind "integer": the kinds are string, int, float, bool, duration, any`},
		{`"config":[{"section":"pay","fields":{"n":"[]map[string]int"}}]`, `kind "[]map[string]int"`},
		{`"config":[{"section":"pay","fields":{"a":"int","a.b":"int"}}]`, `field a is a key, and a.b makes it a table`},
		{`"config":[{"section":"pay","fields":{"a":"int"},"defaults":{"b":1}}]`, `a default for b, which isn't one of its fields`},
		{`"config":[{"section":"pay","fields":{}},{"section":"pay","fields":{}}]`, `config[1] (pay): a second section [pay]`},
		{`"config":[{"section":"pay","fields":{},"x":1}]`, `config[0]: json: unknown field "x"`},
		{`"config_file":1`, `cannot unmarshal number`},
	} {
		_, err := host.DecodeManifest([]byte(withConfig(tc.cfg)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.cfg, err, tc.want)
		}
	}
}

func TestConfigKind(t *testing.T) {
	for k, want := range map[string]bool{
		"string": true, "int": true, "float": true, "bool": true, "duration": true, "any": true,
		"[]duration": true, "map[string]bool": true, "map[string]any": true,
		"": false, "[]": false, "map[int]string": false, "[][]int": false, "url": false,
	} {
		if got := host.ConfigKind(k); got != want {
			t.Errorf("ConfigKind(%q) = %v", k, got)
		}
	}
}
