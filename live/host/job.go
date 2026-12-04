package host

import (
	"fmt"
	"slices"
)

// Job is a function of the host the engine runs from a queue
// (vuka-lang/web#230): enqueued with the engine's job_enqueue, claimed
// and retried by the engine, run as the host's job call — one more
// engine→host call, like a cron's tick. The queue's state lives in the
// engine's store ([server] store), so on a shared store jobs survive an
// engine's restart and any replica may run them.
type Job struct {
	// Name names it in job_enqueue and the job call; names are the
	// jobs' own namespace, unique among them.
	Name string `json:"name"`
	// Queue names the queue it waits in; "" is "default". An engine
	// works each declared queue on its own.
	Queue string `json:"queue,omitempty"`
	// Retries is how many more attempts a failed run gets (0: none). A
	// run the engine loses — its worker died mid-run — spends an
	// attempt too.
	Retries int `json:"retries,omitempty"`
	// Timeout bounds one attempt, in seconds; 0 is the engine's
	// default (600).
	Timeout float64 `json:"timeout,omitempty"`
	// Unique, in seconds, coalesces enqueues: while a job of this name
	// and the same args was enqueued within the window, job_enqueue
	// answers with that job's id instead of a new one. 0: every
	// enqueue is a job.
	Unique float64 `json:"unique,omitempty"`
	// Where is the function and where the host declared it, as a
	// cron's: "mailer.send at mailer.py:12". "": the engine shows the
	// app's name.
	Where string `json:"where,omitempty"`
}

// checkJobs checks the manifest's jobs: each named, by a name no other
// takes, its numbers in range.
func (m *Manifest) checkJobs() error {
	seen := map[string]int{}
	for i, j := range m.Jobs {
		at := fmt.Sprintf("jobs[%d]", i)
		if j == nil {
			return fmt.Errorf("%s: null", at)
		}
		if j.Name == "" {
			return fmt.Errorf("%s: missing \"name\"", at)
		}
		at += " (" + j.Name + ")"
		if !isCronName(j.Name) {
			return fmt.Errorf("%s: %q isn't a job's name: a letter or _, then letters, digits and _ . - : /", at, j.Name)
		}
		if k, ok := seen[j.Name]; ok {
			return fmt.Errorf("%s: a second job named %s (jobs[%d])", at, j.Name, k)
		}
		seen[j.Name] = i
		if j.Queue != "" && !isCronName(j.Queue) {
			return fmt.Errorf("%s: queue %q isn't a queue's name: a letter or _, then letters, digits and _ . - : /", at, j.Queue)
		}
		if j.Retries < 0 || j.Retries > 100 {
			return fmt.Errorf("%s: retries %d, not 0 to 100", at, j.Retries)
		}
		if j.Timeout < 0 || j.Timeout > 24*60*60 {
			return fmt.Errorf("%s: timeout %v, not a number of seconds from 0 (the default) to 86400", at, j.Timeout)
		}
		if j.Unique < 0 || j.Unique > 30*24*60*60 {
			return fmt.Errorf("%s: unique %v, not a number of seconds from 0 (off) to 2592000", at, j.Unique)
		}
	}
	return nil
}

// JobQueue is j's queue's name: Queue, or "default" without one.
func (j *Job) JobQueue() string {
	if j.Queue == "" {
		return "default"
	}
	return j.Queue
}

// Queues are the queues the manifest's jobs name, each once, sorted.
func (m *Manifest) Queues() []string {
	seen := map[string]bool{}
	var out []string
	for _, j := range m.Jobs {
		q := j.JobQueue()
		if !seen[q] {
			seen[q] = true
			out = append(out, q)
		}
	}
	slices.Sort(out)
	return out
}
