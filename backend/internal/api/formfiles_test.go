package api_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/events"
)

func stage(t *testing.T, tn *tenant, token, name, content string) string {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, err := mw.CreateFormFile("file", name)
	must(t, err)
	_, _ = fw.Write([]byte(content))
	must(t, mw.Close())
	req, _ := http.NewRequest("POST", tn.server+"/api/v1/uploads", &b)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	var out struct{ ID string }
	raw := new(bytes.Buffer)
	_, _ = raw.ReadFrom(res.Body)
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, raw)
	}
	resp{Body: raw.Bytes()}.into(&out)
	return out.ID
}

func TestFormFilesAndChoices(t *testing.T) {
	tn := newTenant(t)
	_, reqTok := tn.newUser("requester", "rita")
	_, otherTok := tn.newUser("requester", "omar")
	tn.must201("POST", "/api/v1/custom-fields", tn.token, map[string]any{"key": "colour", "label": "Colour", "type": "select", "options": []string{"Red", "Green", "Blue"}, "kinds": []string{"request"}}, nil)

	expect(t, do("POST", "/api/v1/templates", tn.token, map[string]any{"name": "bad", "kind": "request",
		"layout": []any{map[string]any{"type": "summary"}, map[string]any{"type": "field", "key": "colour", "choices": []string{"Pink"}}}}), 422, "validation_failed")
	expect(t, do("POST", "/api/v1/templates", tn.token, map[string]any{"name": "bad", "kind": "request",
		"layout": []any{map[string]any{"type": "summary", "required": true}}}), 422, "validation_failed")

	var form struct{ ID string }
	tn.must201("POST", "/api/v1/templates", tn.token, map[string]any{"name": "Paint", "kind": "request", "slug": "paint", "requester_visible": true, "layout": []any{
		map[string]any{"type": "summary"},
		map[string]any{"type": "field", "key": "colour", "choices": []string{"Red", "Green"}},
		map[string]any{"type": "page", "text": "Proof"},
		map[string]any{"type": "files", "required": true},
	}}, &form)

	send := func(token, colour string, files []string) resp {
		return do("POST", "/api/v1/tickets", token, map[string]any{"template_id": form.ID, "title": "x", "custom": map[string]any{"colour": colour}, "file_ids": files})
	}
	expect(t, send(reqTok, "Red", nil), 422, "validation_failed") // the file is required
	mine := stage(t, tn, reqTok, "proof.txt", "hello")
	expect(t, send(reqTok, "Blue", []string{mine}), 422, "validation_failed")            // not offered on this form
	expect(t, send(otherTok, "Red", []string{mine}), 422, "validation_failed")           // not their upload
	expect(t, send(reqTok, "Red", []string{mine, mine}), 422, "validation_failed")       // listed twice
	expect(t, send(reqTok, "Red", []string{uuid.NewString()}), 422, "validation_failed") // never uploaded
	r := send(reqTok, "Green", []string{mine})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var made tk
	r.into(&made)
	var files struct {
		Data []struct{ ID, Filename string }
	}
	do("GET", "/api/v1/tickets/"+made.Number+"/attachments", reqTok, nil).into(&files)
	if len(files.Data) != 1 || files.Data[0].Filename != "proof.txt" {
		t.Fatalf("%+v", files)
	}
	if got := do("GET", "/api/v1/attachments/"+files.Data[0].ID, reqTok, nil); got.Status != 200 || string(got.Body) != "hello" {
		t.Fatalf("%d %q", got.Status, got.Body)
	}
	expect(t, send(reqTok, "Red", []string{mine}), 422, "validation_failed") // a file is used once

	// The shared question is renamed under the form: it offers everything again rather than nothing.
	var defs struct{ Data []struct{ ID, Key string } }
	do("GET", "/api/v1/custom-fields", tn.token, nil).into(&defs)
	for _, d := range defs.Data {
		if d.Key == "colour" {
			if r := do("PATCH", "/api/v1/custom-fields/"+d.ID, tn.token, map[string]any{"options": []string{"Teal", "Pink"}}); r.Status != 200 {
				t.Fatalf("%d %s", r.Status, r.Body)
			}
		}
	}
	if r := send(reqTok, "Teal", []string{stage(t, tn, reqTok, "c.txt", "c")}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// Old uploads are cleared unless a saved draft still mentions them.
	kept, dropped := stage(t, tn, reqTok, "a.txt", "a"), stage(t, tn, reqTok, "b.txt", "b")
	tn.must201("POST", "/api/v1/drafts", reqTok, map[string]any{"form": "f:paint", "data": map[string]any{"files": []any{map[string]any{"id": kept}}}}, nil)
	_, err := pool.Exec(context.Background(), `UPDATE staged_files SET created_at = now() - interval '2 days' WHERE id = ANY($1)`, []string{kept, dropped})
	must(t, err)
	must(t, events.Cleanup(context.Background(), pool))
	var left []string
	must(t, pool.QueryRow(context.Background(), `SELECT array_agg(id::text) FROM staged_files WHERE id = ANY($1)`, []string{kept, dropped}).Scan(&left))
	if len(left) != 1 || left[0] != kept {
		t.Fatalf("left %v", left)
	}
}
