// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const staleTail = "after the agent asked, so nothing was done"

// snapshotOf keeps what a target looks like when an agent asks, so that if it changes before
// the approval runs, the approver is told which fields moved and not only that something did.
func snapshotOf(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// staleLabels names fields the way the console does.
var staleLabels = map[string]string{
	"assignee_id": "assignee", "team_id": "team", "ci_id": "asset", "parent_id": "parent ticket",
	"requester_id": "requester", "custom": "custom fields", "owner_id": "owner",
}

// staleFirst puts the fields an approver cares about most at the front.
var staleFirst = []string{"status", "priority", "impact", "urgency", "assignee_id", "team_id", "labels", "title"}

// staleResult says why an approved action did not run: which fields of its target changed
// since the agent asked. Without both snapshots it falls back to saying that something did.
func staleResult(was, now []byte) string {
	changes := changedFields(was, now)
	if len(changes) == 0 {
		return "it changed " + staleTail
	}
	const most = 4
	if len(changes) > most {
		more := len(changes) - most
		changes = append(changes[:most], fmt.Sprintf("%d more %s", more, plural(more, "field", "fields")))
	}
	list := changes[0]
	if n := len(changes); n > 1 {
		list = strings.Join(changes[:n-1], ", ") + " and " + changes[n-1]
	}
	return list + " " + staleTail
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// changedFields lists each top-level field that differs, as "priority changed from P3 to P1",
// or "the description changed" when the values are too long or are ids.
func changedFields(was, now []byte) []string {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(was, &a) != nil || json.Unmarshal(now, &b) != nil || a == nil || b == nil {
		return nil
	}
	var keys []string
	for k := range a {
		if k == "version" || k == "transitions" || strings.HasSuffix(k, "_at") {
			continue // these move on every write, or are worked out, not set
		}
		if !jsonEqual(a[k], b[k]) {
			keys = append(keys, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok && k != "version" && k != "transitions" && !strings.HasSuffix(k, "_at") && !jsonEqual(nil, b[k]) {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(x, y string) int {
		ix, iy := slices.Index(staleFirst, x), slices.Index(staleFirst, y)
		switch {
		case ix >= 0 && iy >= 0:
			return ix - iy
		case ix >= 0:
			return -1
		case iy >= 0:
			return 1
		}
		return strings.Compare(x, y)
	})
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		name := staleLabels[k]
		if name == "" {
			name = strings.ReplaceAll(strings.TrimSuffix(k, "_id"), "_", " ")
		}
		from, okFrom := shownValue(k, a[k])
		to, okTo := shownValue(k, b[k])
		if okFrom && okTo {
			out = append(out, fmt.Sprintf("%s changed from %s to %s", name, from, to))
		} else {
			out = append(out, "the "+name+" changed")
		}
	}
	return out
}

func jsonEqual(x, y json.RawMessage) bool {
	var a, b any
	if len(bytes.TrimSpace(x)) == 0 {
		x = json.RawMessage("null")
	}
	if len(bytes.TrimSpace(y)) == 0 {
		y = json.RawMessage("null")
	}
	if json.Unmarshal(x, &a) != nil || json.Unmarshal(y, &b) != nil {
		return bytes.Equal(x, y)
	}
	ja, _ := json.Marshal(a) // maps marshal with sorted keys, so this compares values
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

// shownValue is a value short and plain enough to put in a sentence. Ids are not: they mean
// nothing to the reader, and naming what they stand for is the console's job.
func shownValue(key string, raw json.RawMessage) (string, bool) {
	var v any
	if len(bytes.TrimSpace(raw)) == 0 {
		return "none", true
	}
	if json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	switch x := v.(type) {
	case nil:
		return "none", true
	case bool:
		if x {
			return "yes", true
		}
		return "no", true
	case float64:
		if key == "priority" {
			return fmt.Sprintf("P%g", x), true
		}
		return fmt.Sprintf("%g", x), true
	case string:
		if x == "" {
			return "none", true
		}
		if len(x) > 40 || strings.Contains(x, "\n") || uuidRE.MatchString(x) {
			return "", false
		}
		if key == "status" {
			return strings.ReplaceAll(x, "_", " "), true
		}
		return `"` + x + `"`, true
	case []any:
		if len(x) == 0 {
			return "none", true
		}
		parts := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok || len(s) > 40 || uuidRE.MatchString(s) {
				return "", false
			}
			parts = append(parts, s)
		}
		if len(parts) > 5 {
			return "", false
		}
		return strings.Join(parts, ", "), true
	}
	return "", false
}
