// Package ticket implements incident / request / problem / change management.
package ticket

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type Kind string

const (
	Incident Kind = "incident"
	Request  Kind = "request"
	Problem  Kind = "problem"
	Change   Kind = "change"
)

var prefixes = map[Kind]string{Incident: "INC", Request: "REQ", Problem: "PRB", Change: "CHG"}

func ValidKind(k string) bool { _, ok := prefixes[Kind(k)]; return ok }

func FormatNumber(k Kind, n int64) string { return fmt.Sprintf("%s-%06d", prefixes[k], n) }

var refRe = regexp.MustCompile(`^(INC|REQ|PRB|CHG)-(\d{1,12})$`)

// ParseNumber turns "INC-000123" into (incident, 123).
func ParseNumber(s string) (Kind, int64, bool) {
	m := refRe.FindStringSubmatch(strings.ToUpper(s))
	if m == nil {
		return "", 0, false
	}
	n, _ := strconv.ParseInt(m[2], 10, 64)
	for k, p := range prefixes {
		if p == m[1] {
			return k, n, true
		}
	}
	return "", 0, false
}

// Statuses. "closed" and "cancelled" are terminal; "pending" pauses SLA clocks.
const (
	New          = "new"
	Open         = "open"
	Pending      = "pending"
	Resolved     = "resolved"
	Closed       = "closed"
	Cancelled    = "cancelled"
	KnownError   = "known_error"
	Scheduled    = "scheduled"
	Implementing = "implementing"
	Review       = "review"
)

func IsTerminal(status string) bool { return status == Closed || status == Cancelled }

type graph map[string][]string

var base = graph{
	New:      {Open, Pending, Resolved, Cancelled},
	Open:     {Pending, Resolved, Cancelled},
	Pending:  {Open, Cancelled},
	Resolved: {Closed, Open},
}

var workflows = map[Kind]graph{
	Incident: base,
	Request:  base,
	// Problems add a "known_error" stage (root cause found, workaround exists).
	Problem: {
		New:        {Open, Cancelled},
		Open:       {KnownError, Pending, Resolved, Cancelled},
		KnownError: {Open, Resolved},
		Pending:    {Open, Cancelled},
		Resolved:   {Closed, Open},
	},
	// Changes are assessed (open), scheduled, implemented, then reviewed.
	Change: {
		New:          {Open, Cancelled},
		Open:         {Scheduled, Cancelled},
		Scheduled:    {Implementing, Open, Cancelled},
		Implementing: {Review, Open},
		Review:       {Resolved, Open},
		Resolved:     {Closed, Open},
	},
}

// CanTransition reports whether kind permits from -> to.
func CanTransition(kind Kind, from, to string) bool {
	for _, s := range workflows[kind][from] {
		if s == to {
			return true
		}
	}
	return false
}

// Next lists the statuses reachable from `from`.
func Next(kind Kind, from string) []string { return workflows[kind][from] }

// RequesterMayTransition limits end users to cancelling, closing (accepting a
// resolution) and reopening their own tickets.
func RequesterMayTransition(from, to string) bool {
	switch {
	case to == Cancelled && (from == New || from == Open || from == Pending):
		return true
	case from == Resolved && (to == Closed || to == Open):
		return true
	}
	return false
}
