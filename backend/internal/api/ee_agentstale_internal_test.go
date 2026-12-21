// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import "testing"

func TestStaleResult(t *testing.T) {
	const tail = " after the agent asked, so nothing was done"
	for _, c := range []struct{ name, was, now, want string }{
		{"no snapshot", ``, ``, "it changed" + tail},
		{"only bookkeeping moved", `{"version":3,"updated_at":"a","transitions":["x"]}`, `{"version":4,"updated_at":"b","transitions":["y"]}`, "it changed" + tail},
		{"priority first, as P", `{"title":"A","priority":3,"urgency":2}`, `{"title":"B","priority":1,"urgency":1}`,
			`priority changed from P3 to P1, urgency changed from 2 to 1 and title changed from "A" to "B"` + tail},
		{"status words", `{"status":"in_progress"}`, `{"status":"on_hold"}`, "status changed from in progress to on hold" + tail},
		{"ids are not shown", `{"assignee_id":"0b7c3f7e-2a1d-4a39-9f0e-3c2a1b0d9e8f"}`, `{"assignee_id":null}`, "the assignee changed" + tail},
		{"long text is not shown", `{"description":"short"}`, `{"description":"a much longer description than anyone wants in a sentence"}`, "the description changed" + tail},
		{"labels", `{"labels":[]}`, `{"labels":["outage","dock-4"]}`, "labels changed from none to outage, dock-4" + tail},
		{"key order inside objects does not count", `{"custom":{"a":1,"b":2}}`, `{"custom":{"b":2,"a":1}}`, "it changed" + tail},
		{"many fields", `{"a":1,"b":1,"c":1,"d":1,"e":1,"f":1}`, `{"a":2,"b":2,"c":2,"d":2,"e":2,"f":2}`,
			"a changed from 1 to 2, b changed from 1 to 2, c changed from 1 to 2, d changed from 1 to 2 and 2 more fields" + tail},
	} {
		if got := staleResult([]byte(c.was), []byte(c.now)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
