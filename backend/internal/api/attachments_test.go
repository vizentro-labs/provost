package api_test

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func upload(ref, token, filename string, content []byte, fields map[string]string) resp {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", filename)
	_, _ = fw.Write(content)
	_ = mw.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/tickets/"+ref+"/attachments", &buf)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, b}
}

func TestAttachments(t *testing.T) {
	tn := newTenant(t)
	_, robTok := tn.newUser("requester", "rob")
	_, eveTok := tn.newUser("requester", "eve")
	_, annTok := tn.newUser("agent", "ann")
	var x tk
	do("POST", "/api/v1/tickets", robTok, map[string]any{"title": "needs a screenshot"}).into(&x)

	// ---- upload, sniffing, sanitising
	r := upload(x.Number, robTok, "../../etc/pass‮wd.txt", []byte("hello attachment"), nil)
	expect(t, r, 201, "")
	var a struct {
		ID          uuid.UUID
		Filename    string
		ContentType string `json:"content_type"`
		Size        int    `json:"size_bytes"`
		SHA256      string
	}
	r.into(&a)
	if a.Filename != "passwd.txt" || a.ContentType != "text/plain" || a.Size != 16 || len(a.SHA256) != 64 {
		t.Fatalf("%+v", a)
	}
	// An HTML file stays a download served as opaque bytes, never inline HTML.
	var h struct{ ID uuid.UUID }
	upload(x.Number, robTok, "evil.html", []byte("<html><script>alert(1)</script></html>"), nil).into(&h)
	d := do("GET", "/api/v1/attachments/"+h.ID.String(), robTok, nil)
	expect(t, d, 200, "")
	if d.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(d.Header.Get("Content-Disposition"), "attachment;") ||
		d.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(d.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("unsafe download headers: %v", d.Header)
	}
	d = do("GET", "/api/v1/attachments/"+a.ID.String(), robTok, nil)
	if string(d.Body) != "hello attachment" || d.Header.Get("Content-Type") != "text/plain" {
		t.Fatalf("download: %q %v", d.Body, d.Header)
	}

	// ---- validation and limits
	expect(t, upload(x.Number, robTok, "empty.txt", nil, nil), 422, "validation_failed")
	expect(t, upload(x.Number, robTok, "big.bin", bytes.Repeat([]byte("x"), 1<<20+1), nil), 413, "attachment_too_large")
	expect(t, upload("INC-999999", robTok, "a.txt", []byte("x"), nil), 404, "not_found")
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/attachments", robTok, map[string]any{"file": "x"}), 400, "bad_request")
	readOnly := tn.mintToken(tn.admin, []string{"tickets:read"})
	expect(t, upload(x.Number, readOnly, "a.txt", []byte("x"), nil), 403, "forbidden")

	// ---- visibility: other requesters see nothing; internal files are agent-only
	expect(t, do("GET", "/api/v1/attachments/"+a.ID.String(), eveTok, nil), 404, "not_found")
	expect(t, upload(x.Number, eveTok, "a.txt", []byte("x"), nil), 404, "not_found")
	expect(t, upload(x.Number, robTok, "secret.txt", []byte("x"), map[string]string{"internal": "true"}), 403, "forbidden")
	var in struct{ ID uuid.UUID }
	upload(x.Number, annTok, "triage.txt", []byte("agent notes"), map[string]string{"internal": "true"}).into(&in)
	var ls struct{ Data []struct{ Filename string } }
	do("GET", "/api/v1/tickets/"+x.Number+"/attachments", robTok, nil).into(&ls)
	for _, f := range ls.Data {
		if f.Filename == "triage.txt" {
			t.Fatal("internal attachment visible to the requester")
		}
	}
	if len(ls.Data) != 2 {
		t.Fatalf("requester should see 2 files, got %d", len(ls.Data))
	}
	do("GET", "/api/v1/tickets/"+x.Number+"/attachments", annTok, nil).into(&ls)
	if len(ls.Data) != 3 {
		t.Fatalf("agent should see 3 files, got %d", len(ls.Data))
	}
	expect(t, do("GET", "/api/v1/attachments/"+in.ID.String(), robTok, nil), 404, "not_found")
	expect(t, do("GET", "/api/v1/attachments/"+in.ID.String(), annTok, nil), 200, "")

	// ---- deletion
	expect(t, do("DELETE", "/api/v1/attachments/"+in.ID.String(), robTok, nil), 404, "not_found")
	expect(t, do("DELETE", "/api/v1/attachments/"+a.ID.String(), eveTok, nil), 404, "not_found")
	expect(t, do("DELETE", "/api/v1/attachments/"+a.ID.String(), robTok, nil), 204, "")
	expect(t, do("GET", "/api/v1/attachments/"+a.ID.String(), robTok, nil), 404, "not_found")
	expect(t, do("DELETE", "/api/v1/attachments/"+h.ID.String(), annTok, nil), 204, "") // agents may remove any file

	// ---- the per-ticket file quota
	for i := 0; i < 49; i++ {
		if r := upload(x.Number, annTok, fmt.Sprintf("f%d.txt", i), []byte("x"), nil); r.Status != 201 {
			t.Fatalf("upload %d: %d %s", i, r.Status, r.Body)
		}
	}
	expect(t, upload(x.Number, annTok, "one-too-many.txt", []byte("x"), nil), 413, "attachment_quota")

	// ---- an audit trail exists and nothing leaks across workspaces
	other := newTenant(t)
	expect(t, do("GET", "/api/v1/attachments/"+in.ID.String(), other.token, nil), 404, "not_found")
	var au struct{ Data []struct{ Action string } }
	do("GET", "/api/v1/audit?entity_id="+x.ID.String()+"&limit=200", tn.token, nil).into(&au)
	seen := map[string]bool{}
	for _, e := range au.Data {
		seen[e.Action] = true
	}
	if !seen["ticket.attachment_added"] || !seen["ticket.attachment_deleted"] {
		t.Fatalf("attachment actions missing from the audit log: %v", seen)
	}
}

func TestCommentAttachments(t *testing.T) {
	tn := newTenant(t)
	_, robTok := tn.newUser("requester", "rob")
	_, annTok := tn.newUser("agent", "ann")
	var x tk
	do("POST", "/api/v1/tickets", robTok, map[string]any{"title": "error screenshot"}).into(&x)
	var f1, f2, secret struct{ ID uuid.UUID }
	upload(x.Number, robTok, "shot.png", []byte("one"), nil).into(&f1)
	upload(x.Number, robTok, "log.txt", []byte("two"), nil).into(&f2)
	upload(x.Number, annTok, "private.txt", []byte("staff only"), map[string]string{"internal": "true"}).into(&secret)
	cpath := "/api/v1/tickets/" + x.Number + "/comments"

	// Posting with files attaches them to the comment and nowhere else.
	r := do("POST", cpath, robTok, map[string]any{"body": "here", "attachment_ids": []uuid.UUID{f1.ID}})
	expect(t, r, 201, "")
	// Reusing a file, using someone else's, or an unknown id is refused.
	expect(t, do("POST", cpath, robTok, map[string]any{"body": "again", "attachment_ids": []uuid.UUID{f1.ID}}), 422, "validation_failed")
	expect(t, do("POST", cpath, robTok, map[string]any{"body": "theirs", "attachment_ids": []uuid.UUID{secret.ID}}), 422, "validation_failed")
	expect(t, do("POST", cpath, robTok, map[string]any{"body": "x", "attachment_ids": []uuid.UUID{uuid.New()}}), 422, "validation_failed")
	// A public comment cannot carry an internal file; an internal note can.
	expect(t, do("POST", cpath, annTok, map[string]any{"body": "oops", "attachment_ids": []uuid.UUID{secret.ID}}), 422, "validation_failed")
	expect(t, do("POST", cpath, annTok, map[string]any{"body": "note", "internal": true, "attachment_ids": []uuid.UUID{secret.ID}}), 201, "")
	// Files only (no text) is a comment too.
	expect(t, do("POST", cpath, robTok, map[string]any{"attachment_ids": []uuid.UUID{f2.ID}}), 201, "")

	var list struct {
		Data []struct {
			Body        string
			Internal    bool
			Attachments []struct{ Filename string }
		}
	}
	do("GET", cpath, annTok, nil).into(&list)
	if len(list.Data) != 3 || len(list.Data[0].Attachments) != 1 || list.Data[0].Attachments[0].Filename != "shot.png" ||
		len(list.Data[1].Attachments) != 1 || list.Data[1].Attachments[0].Filename != "private.txt" || list.Data[2].Attachments[0].Filename != "log.txt" {
		t.Fatalf("staff view: %+v", list)
	}
	// The requester sees their files but not the internal note or its file.
	list.Data = nil
	do("GET", cpath, robTok, nil).into(&list)
	if len(list.Data) != 2 || list.Data[0].Attachments[0].Filename != "shot.png" || list.Data[1].Attachments[0].Filename != "log.txt" {
		t.Fatalf("requester view: %+v", list)
	}
	// The ticket-wide file list still has everything this person may see.
	var all struct{ Data []struct{ Filename string } }
	do("GET", "/api/v1/tickets/"+x.Number+"/attachments", robTok, nil).into(&all)
	if len(all.Data) != 2 {
		t.Fatalf("file list: %+v", all)
	}
}
