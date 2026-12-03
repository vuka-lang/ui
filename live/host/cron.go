package host

import (
	"fmt"
	"strings"
)

// Cron is a function of the host the engine runs on a schedule
// (vuka-lang/web#187): Go's crons (web.App.Cron) for a host app. The
// engine schedules it with Go's scheduler and calls the host's cron call
// at each tick.
type Cron struct {
	// Name names it in the cron call, the logs and the toolbar; names are
	// the crons' own namespace, unique among them.
	Name string `json:"name"`
	// Spec is its schedule as Go's crons take it: five fields, a
	// descriptor (@hourly, @every 30s…), a CRON_TZ= prefix. The engine
	// parses it with Go's parser at ready; the manifest checks only that
	// it isn't empty.
	Spec string `json:"spec"`
	// Where is the function and where the host declared it, as Go's
	// crons show theirs beside their names in the toolbar and in errors:
	// "jobs.sweep at jobs.py:12". "": the engine shows the app's name.
	Where string `json:"where,omitempty"`
}

// checkCrons checks the manifest's crons: each named, by a name no other
// takes, with a spec.
func (m *Manifest) checkCrons() error {
	seen := map[string]int{}
	for i, c := range m.Crons {
		at := fmt.Sprintf("crons[%d]", i)
		if c == nil {
			return fmt.Errorf("%s: null", at)
		}
		if c.Name == "" {
			return fmt.Errorf("%s: missing \"name\"", at)
		}
		at += " (" + c.Name + ")"
		if !isCronName(c.Name) {
			return fmt.Errorf("%s: %q isn't a cron's name: a letter or _, then letters, digits and _ . - : /", at, c.Name)
		}
		if j, ok := seen[c.Name]; ok {
			return fmt.Errorf("%s: a second cron named %s (crons[%d])", at, c.Name, j)
		}
		seen[c.Name] = i
		if strings.TrimSpace(c.Spec) == "" {
			return fmt.Errorf("%s: missing \"spec\": a schedule such as \"*/10 * * * *\" or \"@every 30s\"", at)
		}
	}
	return nil
}

func isCronName(s string) bool {
	for i, r := range s {
		switch {
		case r == '_', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case i > 0 && (r >= '0' && r <= '9' || strings.ContainsRune(".-:/", r)):
		default:
			return false
		}
	}
	return s != ""
}
