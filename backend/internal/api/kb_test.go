package api_test

import (
	"testing"

	"github.com/google/uuid"
)

func TestKnowledgeBase(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "ann")
	_, reqTok := tn.newUser("requester", "rita")

	// requesters cannot write
	expect(t, do("POST", "/api/v1/kb/articles", reqTok, map[string]any{"title": "x", "body": "y"}), 403, "forbidden")
	expect(t, do("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "", "body": "y"}), 422, "validation_failed")

	var a struct {
		ID      uuid.UUID
		Slug    string
		Version int
		Status  string
	}
	tn.must201("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "Reset your VPN password", "body": "Open the portal and choose reset", "tags": []string{"VPN", "vpn", "password"}}, &a)
	if a.Slug != "reset-your-vpn-password" || a.Status != "draft" || a.Version != 1 {
		t.Fatalf("%+v", a)
	}
	var a2 struct{ Slug string }
	tn.must201("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "Reset your VPN password", "body": "dup"}, &a2)
	if a2.Slug != "reset-your-vpn-password-2" {
		t.Fatalf("slug %s", a2.Slug)
	}
	expect(t, do("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "t", "slug": a.Slug, "body": "b"}), 409, "already_exists")

	// drafts are invisible to requesters
	expect(t, do("GET", "/api/v1/kb/articles/"+a.Slug, reqTok, nil), 404, "not_found")
	expect(t, do("GET", "/api/v1/kb/articles/"+a.Slug, agentTok, nil), 200, "")

	// publish, then visible; staff-only audience stays hidden
	expect(t, do("POST", "/api/v1/kb/articles/"+a.Slug+"/publish", agentTok, nil), 200, "")
	expect(t, do("POST", "/api/v1/kb/articles/"+a.Slug+"/publish", agentTok, nil), 409, "no_change")
	expect(t, do("GET", "/api/v1/kb/articles/"+a.Slug, reqTok, nil), 200, "")
	var internal struct{ Slug string }
	tn.must201("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "Internal runbook", "body": "secret steps vpn", "audience": "staff"}, &internal)
	expect(t, do("POST", "/api/v1/kb/articles/"+internal.Slug+"/publish", agentTok, nil), 200, "")
	expect(t, do("GET", "/api/v1/kb/articles/"+internal.Slug, reqTok, nil), 404, "not_found")

	// search
	var page struct{ Data []struct{ Slug, Body string } }
	do("GET", "/api/v1/kb/articles?q=vpn", reqTok, nil).into(&page)
	if len(page.Data) != 1 || page.Data[0].Slug != a.Slug || page.Data[0].Body != "" {
		t.Fatalf("requester search %+v", page.Data)
	}
	page.Data = nil
	do("GET", "/api/v1/kb/articles?q=vpn&status=published", agentTok, nil).into(&page)
	if len(page.Data) != 2 {
		t.Fatalf("agent search %+v", page.Data)
	}

	// edit with versioning + optimistic concurrency
	r := do("PATCH", "/api/v1/kb/articles/"+a.Slug, agentTok, map[string]any{"body": "new body"}, "If-Match", `"1"`)
	expect(t, r, 200, "")
	expect(t, do("PATCH", "/api/v1/kb/articles/"+a.Slug, agentTok, map[string]any{"body": "stale"}, "If-Match", `"1"`), 412, "version_mismatch")
	expect(t, do("PATCH", "/api/v1/kb/articles/"+a.Slug, agentTok, map[string]any{"slug": "other"}), 422, "validation_failed")
	var vs struct{ Data []struct{ Version int } }
	do("GET", "/api/v1/kb/articles/"+a.Slug+"/versions", agentTok, nil).into(&vs)
	if len(vs.Data) != 2 {
		t.Fatalf("versions %+v", vs)
	}
	expect(t, do("GET", "/api/v1/kb/articles/"+a.Slug+"/versions", reqTok, nil), 403, "forbidden")

	// ticket links and suggestions
	tk := tn.ticket(map[string]any{"title": "Cannot reset VPN password"})
	ref := tk.Number
	expect(t, do("POST", "/api/v1/tickets/"+ref+"/kb", agentTok, map[string]any{"article_id": a.ID}), 201, "")
	expect(t, do("POST", "/api/v1/tickets/"+ref+"/kb", agentTok, map[string]any{"article_id": a.ID}), 201, "")
	var linked struct{ Data []struct{ Slug string } }
	do("GET", "/api/v1/tickets/"+ref+"/kb", agentTok, nil).into(&linked)
	if len(linked.Data) != 1 {
		t.Fatalf("linked %+v", linked)
	}
	var sug struct{ Data []struct{ Slug string } }
	do("GET", "/api/v1/tickets/"+ref+"/kb/suggest", agentTok, nil).into(&sug)
	if len(sug.Data) == 0 {
		t.Fatalf("no suggestions")
	}
	expect(t, do("DELETE", "/api/v1/tickets/"+ref+"/kb/"+a.ID.String(), agentTok, nil), 204, "")

	// archive hides it again; delete is admin only
	expect(t, do("POST", "/api/v1/kb/articles/"+a.Slug+"/archive", agentTok, nil), 200, "")
	expect(t, do("GET", "/api/v1/kb/articles/"+a.Slug, reqTok, nil), 404, "not_found")
	expect(t, do("DELETE", "/api/v1/kb/articles/"+a.Slug, agentTok, nil), 403, "forbidden")
	expect(t, do("DELETE", "/api/v1/kb/articles/"+a.Slug, tn.token, nil), 204, "")
}

func TestFeaturedArticles(t *testing.T) {
	tn := newTenant(t)
	_, agentTok := tn.newUser("agent", "ann")
	_, reqTok := tn.newUser("requester", "rita")
	var first struct{ Slug string }
	for i := 0; i < 8; i++ {
		var a struct{ Slug string }
		tn.must201("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "Printer help " + string(rune('A'+i)), "body": "Turn it off and on", "featured": true}, &a)
		if i == 0 {
			first = a
		}
		expect(t, do("POST", "/api/v1/kb/articles/"+a.Slug+"/publish", agentTok, nil), 200, "")
	}
	// A ninth does not fit, on create or by editing.
	expect(t, do("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "One too many", "body": "x", "featured": true}), 422, "validation_failed")
	var extra struct{ Slug string }
	tn.must201("POST", "/api/v1/kb/articles", agentTok, map[string]any{"title": "Plain", "body": "x"}, &extra)
	expect(t, do("PATCH", "/api/v1/kb/articles/"+extra.Slug, agentTok, map[string]any{"featured": true}), 422, "validation_failed")
	// Unfeaturing makes room.
	expect(t, do("PATCH", "/api/v1/kb/articles/"+first.Slug, agentTok, map[string]any{"featured": false}), 200, "")
	expect(t, do("PATCH", "/api/v1/kb/articles/"+extra.Slug, agentTok, map[string]any{"featured": true}), 200, "")
	// End users see featured articles only once published; the unpublished one stays out.
	var list struct{ Data []struct{ Title string } }
	do("GET", "/api/v1/kb/articles?featured=true", reqTok, nil).into(&list)
	if len(list.Data) != 7 {
		t.Fatalf("featured for requester: %d", len(list.Data))
	}
	// Suggestions as someone types: any word may match.
	do("GET", "/api/v1/kb/articles?q=printer+broken&match=any", reqTok, nil).into(&list)
	if len(list.Data) == 0 {
		t.Fatal("match=any found nothing")
	}
	do("GET", "/api/v1/kb/articles?q=printer+broken", reqTok, nil).into(&list)
	if len(list.Data) != 0 {
		t.Fatal("default search should need every word")
	}
}
