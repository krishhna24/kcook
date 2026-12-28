package bench

import (
	"errors"
	"fmt"
	"regexp"
)

type PinHistory struct {
	Repo         string      `json:"repo"`
	Added        GitCommit   `json:"added"`
	ReachedTrunk GitCommit   `json:"reached_trunk"`
	FirstRelease string      `json:"first_release"`
	Pin          GitCommit   `json:"pin"`
	PinReason    string      `json:"pin_reason"`
	Probes       []PinProbe  `json:"probes"`
	Related      []GitCommit `json:"related,omitempty"`
	Commands     []string    `json:"commands"`
}

type GitCommit struct {
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Subject string `json:"subject,omitempty"`
	Note    string `json:"note,omitempty"`
}

type PinProbe struct {
	File string `json:"file"`
	Text string `json:"text"`
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (h *PinHistory) Validate(p *Pin) error {
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	for name, c := range map[string]GitCommit{"added": h.Added, "reached_trunk": h.ReachedTrunk, "pin": h.Pin} {
		if !fullSHA.MatchString(c.Commit) {
			bad("history.%s.commit %q is not a full hash", name, c.Commit)
		}
		if c.Date == "" {
			bad("history.%s.date empty", name)
		}
	}
	for i, c := range h.Related {
		if !fullSHA.MatchString(c.Commit) {
			bad("history.related[%d].commit %q is not a full hash", i, c.Commit)
		}
	}
	if h.Repo == "" || h.FirstRelease == "" || h.PinReason == "" {
		bad("history needs repo, first_release and pin_reason")
	}
	if len(h.Probes) == 0 || len(h.Commands) == 0 {
		bad("history needs probes and commands")
	}
	if p.PinRef != h.Pin.Commit {
		bad("pin.pin_ref %q differs from history.pin.commit %q", p.PinRef, h.Pin.Commit)
	}
	if p.AddedInVerified && "version-"+p.AddedIn != h.FirstRelease {
		bad("pin.added_in %q does not match history.first_release %q", p.AddedIn, h.FirstRelease)
	}
	return errors.Join(errs...)
}
