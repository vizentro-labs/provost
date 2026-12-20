// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/licence"
)

func TestFullExportIsFreeAndComplete(t *testing.T) {
	tn := newTenant(t)
	free, _ := licensedServer(t, time.Now())
	x := tn.ticket(map[string]any{"title": "Export me", "impact": 2, "urgency": 2})
	expect(t, do("POST", "/api/v1/tickets/"+x.Number+"/comments", tn.token, map[string]any{"body": "a comment"}), 201, "")
	far := newTenant(t)
	far.ticket(map[string]any{"title": "Not yours", "impact": 2, "urgency": 2})
	_, ann := tn.newUser("agent", "ann")
	expect(t, gatedDo(free.URL, "GET", "/api/v1/export", ann, nil), 403, "forbidden")
	expect(t, gatedDo(free.URL, "GET", "/api/v1/export", tn.adminApp(), nil), 403, "forbidden")

	r := gatedDo(free.URL, "GET", "/api/v1/export", tn.token, nil)
	expect(t, r, 200, "")
	z, err := zip.NewReader(bytes.NewReader(r.Body), int64(len(r.Body)))
	must(t, err)
	files := map[string]string{}
	for _, f := range z.File {
		rc, err := f.Open()
		must(t, err)
		b, err := io.ReadAll(rc)
		must(t, err)
		files[f.Name] = string(b)
	}
	all := strings.Join(func() (v []string) {
		for _, f := range files {
			v = append(v, f)
		}
		return
	}(), "\n")
	var row map[string]any
	must(t, json.Unmarshal([]byte(files["data/tickets.ndjson"]), &row))
	if row["title"] != "Export me" || row["id"] != x.ID.String() || !strings.Contains(files["data/ticket_comments.ndjson"], "a comment") || strings.Count(files["data/users.ndjson"], "\n") != 2 {
		t.Fatalf("%v", files)
	}
	if !strings.Contains(files["manifest.json"], `"tickets":1`) || files["README.txt"] == "" {
		t.Fatalf("manifest %s", files["manifest.json"])
	}
	for _, no := range []string{"Not yours", "password_hash", "token_hash", "tsv", "_enc"} {
		if strings.Contains(all, no) {
			t.Fatalf("the export holds %q", no)
		}
	}
	if r := do("GET", "/api/v1/audit?action=workspace.exported", tn.token, nil); !strings.Contains(string(r.Body), "workspace.exported") {
		t.Fatal("not audited")
	}
}

func TestBranding(t *testing.T) {
	tn := newTenant(t)
	var buf bytes.Buffer
	must(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	get := func(url, tok string) (b struct{ Name, Accent, Logo string }) {
		t.Helper()
		r := gatedDo(url, "GET", "/api/v1/branding", tok, nil)
		expect(t, r, 200, "")
		r.into(&b)
		return b
	}
	for _, bad := range []map[string]any{{"accent": "red"}, {"accent": "#ffdd00"}, {"name": strings.Repeat("x", 61)}, {"logo": "data:image/svg+xml;base64,PHN2Zy8+"}, {"logo": "x"}} {
		expect(t, do("PUT", "/api/v1/branding", tn.token, bad), 422, "validation_failed")
	}
	expect(t, do("PUT", "/api/v1/branding", tn.token, map[string]any{"name": "Acme Help", "accent": "#0A5C36", "logo": logo}), 200, "")
	if b := get(srv.URL, tn.token); b.Name != "Acme Help" || b.Accent != "#0a5c36" || b.Logo != logo {
		t.Fatalf("%+v", b)
	}
	// Leaving the logo out keeps it.
	expect(t, do("PUT", "/api/v1/branding", tn.token, map[string]any{"name": "Acme", "accent": ""}), 200, "")
	if b := get(srv.URL, tn.token); b.Name != "Acme" || b.Accent != "" || b.Logo != logo {
		t.Fatalf("%+v", b)
	}
	// This server has many workspaces, so a stranger learns nothing; nor does another workspace.
	if b := get(srv.URL, ""); b.Name != "" || b.Logo != "" {
		t.Fatalf("%+v", b)
	}
	if b := get(srv.URL, newTenant(t).token); b.Name != "" {
		t.Fatalf("%+v", b)
	}
	// Without the licence the standard look returns, and it can still be removed.
	free, _ := licensedServer(t, time.Now())
	if b := get(free.URL, tn.token); b.Name != "" {
		t.Fatalf("%+v", b)
	}
	expect(t, gatedDo(free.URL, "PUT", "/api/v1/branding", tn.token, map[string]any{"name": "x"}), 402, "licence_required")
	expect(t, gatedDo(free.URL, "DELETE", "/api/v1/branding", tn.token, nil), 204, "")
}

// The settings of the three kinds of background work: secrets are never returned and never follow
// a changed address, a licence gates them, and workspaces are apart.
func TestBackgroundWorkSettings(t *testing.T) {
	for _, c := range []struct {
		path, feature string
		body          map[string]any
		move          map[string]any // a change that needs the secret again
		bad           []map[string]any
	}{
		{"/api/v1/audit/streams", licence.AuditExport, map[string]any{"name": "SIEM", "type": "splunk", "url": "https://splunk.example:8088", "secret": "topsecret"},
			map[string]any{"url": "https://other.example"},
			[]map[string]any{{"type": "syslog"}, {"url": "ftp://x"}, {"secret": ""}, {"from": "monday"}}},
		{"/api/v1/data-exports", licence.DataExport, map[string]any{"name": "Lake", "type": "s3", "endpoint": "https://s3.example", "region": "eu-west-1", "bucket": "b-1", "prefix": "a/b", "key_id": "AK", "secret": "topsecret"},
			map[string]any{"endpoint": "https://other.example"},
			[]map[string]any{{"type": "ftp"}, {"bucket": ""}, {"region": "EU West"}, {"prefix": "../x"}, {"secret": ""}, {"hour_utc": 24}}},
		{"/api/v1/asset-sources", licence.AssetSync, map[string]any{"name": "Intune", "type": "intune", "tenant_id": "contoso.onmicrosoft.com", "client_id": uuid.NewString(), "secret": "topsecret"},
			nil,
			[]map[string]any{{"type": "jamf"}, {"tenant_id": "a/b"}, {"client_id": "x"}, {"secret": ""}, {"every_hours": 0}}},
	} {
		tn := newTenant(t)
		for _, b := range c.bad {
			body := map[string]any{}
			for k, v := range c.body {
				body[k] = v
			}
			for k, v := range b {
				body[k] = v
			}
			expect(t, do("POST", c.path, tn.token, body), 422, "validation_failed")
		}
		r := do("POST", c.path, tn.token, c.body)
		expect(t, r, 201, "")
		if strings.Contains(string(r.Body), "topsecret") {
			t.Fatalf("%s returned the secret", c.path)
		}
		var made struct{ ID uuid.UUID }
		r.into(&made)
		one := c.path + "/" + made.ID.String()
		if c.move != nil {
			expect(t, do("PATCH", one, tn.token, c.move), 422, "validation_failed")
			c.move["secret"] = "new"
			expect(t, do("PATCH", one, tn.token, c.move), 200, "")
		}
		expect(t, do("PATCH", one, tn.token, map[string]any{"active": false}), 200, "")
		far := newTenant(t)
		expect(t, do("PATCH", one, far.token, map[string]any{"name": "x"}), 404, "not_found")
		expect(t, do("DELETE", one, far.token, nil), 404, "not_found")
		if r := do("GET", c.path, far.token, nil); strings.Contains(string(r.Body), made.ID.String()) {
			t.Fatalf("%s crossed workspaces", c.path)
		}
		_, ann := tn.newUser("agent", "ann")
		expect(t, do("GET", c.path, ann, nil), 403, "forbidden")
		free, _ := licensedServer(t, time.Now())
		expect(t, gatedDo(free.URL, "POST", c.path, tn.token, c.body), 402, "licence_required")
		only, _ := licensedServer(t, time.Now().Add(time.Hour), c.feature)
		expect(t, gatedDo(only.URL, "PATCH", one, tn.token, map[string]any{"name": "Renamed"}), 200, "")
		expect(t, gatedDo(free.URL, "DELETE", one, tn.token, nil), 204, "")
	}
}

func TestAzureExportTakesAPastedSASURL(t *testing.T) {
	tn := newTenant(t)
	r := do("POST", "/api/v1/data-exports", tn.token, map[string]any{"name": "A", "type": "azure", "endpoint": "https://acc.blob.core.windows.net/lake?sv=2022&sig=hidden"})
	expect(t, r, 201, "")
	if strings.Contains(string(r.Body), "hidden") || !strings.Contains(string(r.Body), `"https://acc.blob.core.windows.net/lake"`) {
		t.Fatalf("%s", r.Body)
	}
}
