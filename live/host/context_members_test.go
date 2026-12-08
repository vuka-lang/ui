package host_test

import (
	"strings"
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

func membersManifest(path string) string {
	return `{"v":0,"name":"app","context":[{"name":"shared","fields":["nav","name"],"members":{"nav":["users","open"]}}],
	"routes":[{"path":"/","component":"Home"}],
	"components":[{"name":"Home","ir":{"s":["<p>","</p>"],"d":[{"t":"v","p":` + path + `,"esc":"text"}]},"state":{},"events":[]}]}`
}

func TestContextMembersCheckNestedReads(t *testing.T) {
	if _, err := host.DecodeManifest([]byte(membersManifest(`["ctx","shared","nav","users"]`))); err != nil {
		t.Fatalf("a listed member reads: %v", err)
	}
	_, err := host.DecodeManifest([]byte(membersManifest(`["ctx","shared","nav","usres"]`)))
	if err == nil || !strings.Contains(err.Error(), `has no member "usres"`) || !strings.Contains(err.Error(), "did you mean") {
		t.Fatalf("a misspelt member: %v", err)
	}
	if _, err := host.DecodeManifest([]byte(membersManifest(`["ctx","shared","name","anything"]`))); err != nil {
		t.Fatalf("a path with no members listed reads any: %v", err)
	}
	bad := strings.Replace(membersManifest(`["ctx","shared","name"]`), `"users"`, `"us ers"`, 1)
	if _, err := host.DecodeManifest([]byte(bad)); err == nil || !strings.Contains(err.Error(), "isn't a member's name") {
		t.Fatalf("a bad member name: %v", err)
	}
}
