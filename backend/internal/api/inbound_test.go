package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestInboundEmailToTicket(t *testing.T) {
	tn := newTenant(t)
	// The mail integration is an admin-role service account holding only `inbound`.
	var sa struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/service-accounts", tn.token, map[string]any{"name": "mail-gw", "kind": "service", "role": "admin"}, &sa)
	var tok struct{ Token string }
	tn.must201("POST", "/api/v1/tokens", tn.token, map[string]any{"name": "inbound", "user_id": sa.ID, "scopes": []string{"inbound"}}, &tok)
	gw := tok.Token
	_, agentTok := tn.newUser("agent", "ann")
	msg := func(m map[string]any) resp { return do("POST", "/api/v1/inbound/email", gw, m) }
	good := func(from, subject, text, id string) map[string]any {
		return map[string]any{"from": from, "subject": subject, "text": text, "message_id": id, "auth_results": "mx.example.com; dmarc=pass header.from=" + strings.TrimSuffix(from[strings.Index(from, "@")+1:], ">")}
	}

	expect(t, do("POST", "/api/v1/inbound/email", agentTok, good("a@x.test", "s", "t", "<1@x>")), 403, "forbidden") // needs the scope
	expect(t, msg(good("rob@x.test", "Hi", "hello", "<1@x>")), 403, "forbidden")                                    // disabled by default

	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"inbound_email": map[string]any{"enabled": true, "default_kind": "bogus"}}), 422, "validation_failed")
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"inbound_email": map[string]any{"enabled": true}}), 200, "")

	// ---- safeguards
	unauth := good("rob@x.test", "Hi", "hello", "<2@x>")
	delete(unauth, "auth_results")
	expect(t, msg(unauth), 422, "sender_not_authenticated")
	expect(t, msg(good("stranger@x.test", "Help", "my laptop", "<3@x>")), 422, "unknown_sender")
	auto := good("rob@x.test", "Out of office", "away", "<4@x>")
	auto["auto_submitted"] = "auto-replied"
	r := msg(auto)
	expect(t, r, 200, "")
	if !strings.Contains(string(r.Body), "ignored") {
		t.Fatalf("auto-reply must be ignored: %s", r.Body)
	}

	// ---- unknown sender allowed -> requester auto-created, ticket opened as them
	expect(t, do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"inbound_email": map[string]any{"auto_create_users": true}}), 200, "")
	var created struct {
		Action, Ticket string
		TicketID       uuid.UUID `json:"ticket_id"`
	}
	r = msg(good("Sam Stranger <sam@x.test>", "Laptop won't boot", "It beeps.\n\nOn Mon, X wrote:\n> old", "<5@x>"))
	expect(t, r, 201, "")
	r.into(&created)
	if created.Action != "created" || !strings.HasPrefix(created.Ticket, "REQ-") {
		t.Fatalf("%+v", created)
	}
	var sam struct {
		Data []struct {
			ID         uuid.UUID
			Role, Name string
		}
	}
	do("GET", "/api/v1/users?q=sam@x.test", tn.token, nil).into(&sam)
	if len(sam.Data) != 1 || sam.Data[0].Role != "requester" || sam.Data[0].Name != "Sam Stranger" {
		t.Fatalf("sender not auto-created as a requester: %+v", sam)
	}
	var tkt struct {
		RequesterID uuid.UUID `json:"requester_id"`
		Description string
		Title       string
	}
	do("GET", "/api/v1/tickets/"+created.Ticket, tn.token, nil).into(&tkt)
	if tkt.RequesterID != sam.Data[0].ID || tkt.Title != "Laptop won't boot" || strings.Contains(tkt.Description, "old") {
		t.Fatalf("ticket wrong: %+v", tkt)
	}

	// ---- a reply becomes a comment; redelivery is a no-op
	reply := good("sam@x.test", "Re: ["+created.Ticket+"] Laptop won't boot", "Still broken.\n\n> quoted", "<6@x>")
	r = msg(reply)
	expect(t, r, 201, "")
	if !strings.Contains(string(r.Body), `"commented"`) {
		t.Fatalf("%s", r.Body)
	}
	r = msg(reply)
	expect(t, r, 200, "")
	if !strings.Contains(string(r.Body), "duplicate") {
		t.Fatalf("redelivery must be a no-op: %s", r.Body)
	}
	var cm struct{ Data []struct{ Body string } }
	do("GET", "/api/v1/tickets/"+created.Ticket+"/comments", tn.token, nil).into(&cm)
	if len(cm.Data) != 1 || cm.Data[0].Body != "Still broken." {
		t.Fatalf("expected exactly one trimmed comment: %+v", cm)
	}

	// ---- permissions are the sender's: another requester cannot reply into this ticket
	do("PATCH", "/api/v1/workspace", tn.token, map[string]any{"inbound_email": map[string]any{"auto_create_users": true}})
	other := good("mallory@x.test", "Re: ["+created.Ticket+"] hi", "injecting", "<7@x>")
	expect(t, msg(other), 404, "not_found")

	// ---- raw RFC 822 body, thread header wins over subject
	raw := "From: sam@x.test\r\nSubject: Re: wrong subject\r\nMessage-ID: <8@x>\r\nIn-Reply-To: <ticket-" + created.TicketID.String() + "@example.com>\r\n" +
		"Authentication-Results: mx; dmarc=pass\r\nContent-Type: text/plain\r\n\r\nvia thread header\r\n"
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/inbound/email", bytes.NewReader([]byte(raw)))
	req.Header.Set("Authorization", "Bearer "+gw)
	req.Header.Set("Content-Type", "message/rfc822")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("rfc822: %d", res.StatusCode)
	}
	do("GET", "/api/v1/tickets/"+created.Ticket+"/comments", tn.token, nil).into(&cm)
	if len(cm.Data) != 2 {
		t.Fatalf("thread-header reply not added: %+v", cm)
	}

	// ---- audit attributes the action to the sender, not the gateway
	var a struct {
		Data []struct {
			ActorID uuid.UUID `json:"actor_id"`
			Action  string
		}
	}
	b, _ := json.Marshal(nil)
	_ = b
	do("GET", "/api/v1/audit?action=ticket.commented&limit=5", tn.token, nil).into(&a)
	if len(a.Data) == 0 || a.Data[0].ActorID != sam.Data[0].ID {
		t.Fatalf("audit actor should be the email sender: %+v", a)
	}
}
