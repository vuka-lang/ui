package live_test

import (
	"testing"

	"github.com/vuka-lang/ui/v2/live/host"
)

// A form's onSuccess, onError and onInvalid are chains the browser runs after
// a submit: a host page writes them as a command list.

const formChainManifest = `{
  "v": 0, "name": "chain",
  "routes": [{"path": "/", "component": "Chain"}],
  "components": [{
    "name": "Chain",
    "ir": {"s": ["<div>", "</div>"], "d": [
      {"t": "kit", "component": "ui.Form", "props": {
        "for": {"p": ["signup"]},
        "onSubmit": {"event": "save"},
        "onSuccess": {"ops": [["hide", {"to": {"sel": "#dialog"}}]]},
        "onError": {"ops": [["show", {"to": {"sel": "#help"}}]]},
        "onInvalid": {"ops": [["add_class", {"to": {"sel": "#f"}, "names": ["bad"]}]]}}}]},
    "state": {"signup": {"kind": "form", "form": {"type": "Signup", "fields": [{"name": "name", "kind": "string", "validate": "required"}]}}},
    "events": ["save"]
  }]
}`

func TestHostFormChains(t *testing.T) {
	m, err := host.DecodeManifest([]byte(formChainManifest))
	if err != nil {
		t.Fatal(err)
	}
	app, err := host.NewApp(m, &fnBridge{
		mount: func(host.MountRequest) (host.MountResult, error) {
			return host.MountResult{State: map[string]any{}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := hostClient(t, app, "/")
	mustHave(t, c.HTML(), "the chains", `data-vk-js-vksuccess=`, `data-vk-js-vkerror=`, `data-vk-js-vkinvalid=`, `#dialog`, `#help`, `bad`)
}

func TestHostFormChainIsChecked(t *testing.T) {
	bad := `{"v":0,"name":"c","routes":[{"path":"/","component":"C"}],"components":[{"name":"C","ir":{"s":["",""],"d":[{"t":"kit","component":"ui.Form","props":{"for":{"p":["f"]},"onSuccess":{"event":"save"}}}]},"state":{"f":{"kind":"form","form":{"type":"F","fields":[{"name":"a","kind":"string"}]}}},"events":["save"]}]}`
	m, err := host.DecodeManifest([]byte(bad))
	if err == nil {
		_, err = host.NewApp(m, &fnBridge{})
	}
	if err == nil {
		t.Fatal("an event in a chain's place was taken")
	}
}
