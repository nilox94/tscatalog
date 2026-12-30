package lifecycle

import (
	"fmt"
	"strings"

	"github.com/nilox94/tscatalog/internal/catalog"
)

// Action is what a restart should do to the local process.
type Action int

const (
	ActionNone Action = iota
	ActionStart
	ActionRestart
)

// Decision is whether restarting the process can fix a row.
type Decision struct {
	Action Action
	// Note explains ActionNone. Empty when a restart will run.
	Note string
}

// Decide says whether restarting the process can fix this row.
// not-approved and draining are skipped even when the local process is down.
// A healthy local process is not restarted.
func Decide(s catalog.Service, rep Report, owned bool) Decision {
	switch {
	case strings.Contains(rep.Host, "not-approved"):
		return Decision{Note: "host is not-approved; restart will not fix it"}
	case strings.Contains(rep.Host, "draining"):
		return Decision{Note: "host is draining; restart will not fix it"}
	}
	if LocalHealthy(s, rep) {
		if !rep.OK && owned {
			return Decision{Action: ActionRestart}
		}
		return Decision{Note: "local process is healthy"}
	}
	if rep.Bind == "error" {
		if rep.Local != "" {
			return Decision{Note: rep.Local}
		}
		return Decision{Note: "bad local address"}
	}
	if !s.Launch.Defined() {
		return Decision{Note: "no launch in catalog"}
	}
	if rep.Bind == "down" {
		return Decision{Action: ActionStart}
	}
	if !owned {
		return Decision{Note: fmt.Sprintf("something else holds %s", s.Local)}
	}
	return Decision{Action: ActionRestart}
}
