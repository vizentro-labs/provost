// Copyright (c) 2026 Vizentro. All rights reserved.
// Provost Enterprise Licence: this file is NOT covered by the AGPL. See /ee/LICENSE.md.

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
)

// Asset sync reads the devices Microsoft Intune manages and keeps one asset per device. Intune
// decides the name and the attributes listed in device.attributes; everything else on the asset,
// its status included, belongs to people. It only ever reads from Microsoft.

type device struct {
	ID           string `json:"id"`
	Name         string `json:"deviceName"`
	OS           string `json:"operatingSystem"`
	OSVersion    string `json:"osVersion"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Serial       string `json:"serialNumber"`
	User         string `json:"userPrincipalName"`
	Compliance   string `json:"complianceState"`
	Ownership    string `json:"managedDeviceOwnerType"`
	Enrolled     string `json:"enrolledDateTime"`
	EntraID      string `json:"azureADDeviceId"`
}

// deviceFields is what is asked of Microsoft. The last check-in time is left out on purpose: it
// changes every day, and every device would then be a change in the history every day.
const deviceFields = "id,deviceName,operatingSystem,osVersion,manufacturer,model,serialNumber,userPrincipalName,complianceState,managedDeviceOwnerType,enrolledDateTime,azureADDeviceId"

func (d device) attributes() map[string]string {
	return map[string]string{"os": d.OS, "os_version": d.OSVersion, "manufacturer": d.Manufacturer, "model": d.Model, "serial_number": d.Serial, "user": d.User,
		"compliance": d.Compliance, "ownership": d.Ownership, "enrolled_at": d.Enrolled, "entra_device_id": d.EntraID, "intune_id": d.ID}
}

func (d device) class() string {
	switch os := strings.ToLower(d.OS); {
	case strings.Contains(os, "ios"), strings.Contains(os, "ipados"), strings.Contains(os, "android"):
		return "mobile"
	}
	return "computer"
}

func (d device) hash() []byte {
	b, _ := json.Marshal(d)
	h := sha256.Sum256(b)
	return h[:]
}

func clipBytes(s string, n int) string { // at most n bytes, never half a character
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

type syncResult struct {
	Devices int `json:"devices"`
	Created int `json:"created"`
	Updated int `json:"updated"`
	Retired int `json:"retired"`
	Skipped int `json:"skipped"`
}

func (e *eeWorker) syncAssets(ctx context.Context, id uuid.UUID) {
	var ws uuid.UUID
	var tenant, client string
	var enc []byte
	var every, fails int
	var retire bool
	err := e.pool.QueryRow(ctx, `SELECT workspace_id, tenant_id, client_id, secret_enc, every_hours, retire, failures FROM asset_sources WHERE id=$1`, id).
		Scan(&ws, &tenant, &client, &enc, &every, &retire, &fails)
	if err != nil {
		return
	}
	var res syncResult
	var note string
	secret, err := e.box.Open(enc, id[:])
	if err != nil {
		err = errors.New("the stored secret cannot be decrypted; enter it again")
	} else {
		var devices []device
		if devices, err = e.intuneDevices(ctx, tenant, client, string(secret)); err == nil {
			res, note, err = e.applyDevices(ctx, ws, id, devices, retire)
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	next := time.Now().Add(time.Duration(every) * time.Hour)
	if err != nil {
		note = err.Error()
		fails++
		next = time.Now().Add(min(waitAfter(fails+2), time.Duration(every)*time.Hour))
		e.log.Warn("asset sync failed", "id", id, "err", err)
	} else {
		fails = 0
	}
	if _, derr := e.pool.Exec(ctx, `UPDATE asset_sources SET lease_until=NULL, next_at=$2, failures=$3, last_run_at=now(), last_error=$4,
		last_ok_at = CASE WHEN $5 THEN now() ELSE last_ok_at END, last_result = CASE WHEN $5 THEN $6::jsonb ELSE last_result END WHERE id=$1`, id, next, fails, clipBytes(note, 500), err == nil, res); derr != nil {
		e.log.Error("asset sync", "id", id, "err", derr)
	}
}

// graph sends a request to Microsoft and decodes the answer, waiting when told to slow down.
func (e *eeWorker) graph(ctx context.Context, build func() (*http.Request, error), out any) error {
	for try := 0; ; try++ {
		req, err := build()
		if err != nil {
			return errors.New("the request could not be made")
		}
		resp, err := e.http.Do(req)
		if err != nil {
			return errors.New("could not reach Microsoft: " + reason(err))
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return errors.New("Microsoft's answer broke off")
		}
		if resp.StatusCode == 200 {
			if json.Unmarshal(body, out) != nil {
				return errors.New("Microsoft's answer could not be read")
			}
			return nil
		}
		if (resp.StatusCode == 429 || resp.StatusCode == 503) && try < 3 {
			wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			select {
			case <-ctx.Done():
				return errors.New("it took too long")
			case <-time.After(time.Duration(min(max(wait, 1), 120)) * time.Second):
			}
			continue
		}
		var oauth struct {
			Desc string `json:"error_description"`
		}
		var api struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &oauth)
		_ = json.Unmarshal(body, &api)
		msg := oauth.Desc
		if msg == "" {
			msg = api.Error.Code
		}
		msg, _, _ = strings.Cut(msg, "\r\n") // the rest is trace ids
		if resp.StatusCode == 403 {
			msg = strings.TrimPrefix(msg+"; ", "; ") + "the app needs the application permission DeviceManagementManagedDevices.Read.All, with admin consent"
		}
		return fmt.Errorf("Microsoft answered %d: %s", resp.StatusCode, clipBytes(msg, 300))
	}
}

// intuneDevices returns every managed device, or an error: never a part of them.
func (e *eeWorker) intuneDevices(ctx context.Context, tenant, client, secret string) ([]device, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	form := url.Values{"client_id": {client}, "client_secret": {secret}, "grant_type": {"client_credentials"}, "scope": {"https://graph.microsoft.com/.default"}}.Encode()
	if err := e.graph(ctx, func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, e.loginURL+"/"+url.PathEscape(tenant)+"/oauth2/v2.0/token", strings.NewReader(form))
		if err == nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return r, err
	}, &tok); err != nil {
		return nil, err
	}
	if tok.AccessToken == "" {
		return nil, errors.New("Microsoft gave no access token")
	}
	base, err := url.Parse(e.graphURL)
	if err != nil {
		return nil, err
	}
	var all []device
	next := e.graphURL + "/v1.0/deviceManagement/managedDevices?$top=500&$select=" + deviceFields
	for pages := 0; next != ""; pages++ {
		u, err := url.Parse(next)
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || pages > 2000 {
			return nil, errors.New("Microsoft's answer had an unexpected next page") // the token must not go to another host
		}
		var page struct {
			Value []device `json:"value"`
			Next  string   `json:"@odata.nextLink"`
		}
		if err := e.graph(ctx, func() (*http.Request, error) {
			r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
			if err == nil {
				r.Header.Set("Authorization", "Bearer "+tok.AccessToken)
			}
			return r, err
		}, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Value...)
		next = page.Next
	}
	return all, nil
}

// applyDevices brings the assets in line with the devices. A device that cannot be saved is
// skipped and noted; the others still go through.
func (e *eeWorker) applyDevices(ctx context.Context, ws, source uuid.UUID, devices []device, retire bool) (res syncResult, note string, err error) {
	type link struct {
		CI      uuid.UUID
		Hash    []byte
		Missing bool
	}
	links := map[string]link{}
	rows, err := e.pool.Query(ctx, `SELECT external_id, ci_id, hash, missing FROM asset_source_links WHERE source_id=$1`, source)
	if err != nil {
		return res, "", errors.New("the database could not be read")
	}
	var ext string
	var l link
	if _, err := pgx.ForEachRow(rows, []any{&ext, &l.CI, &l.Hash, &l.Missing}, func() error {
		links[ext] = link{l.CI, bytes.Clone(l.Hash), l.Missing}
		return nil
	}); err != nil {
		return res, "", errors.New("the database could not be read")
	}
	p := &auth.Principal{WorkspaceID: ws, Role: "admin", Kind: "service", Scopes: []string{"admin"}} // no user: the audit log shows the system
	seen := map[string]bool{}
	skip := func(d device, err error) {
		res.Skipped++
		if note == "" {
			name := d.Name
			if name == "" {
				name = d.ID
			}
			note = "skipped " + name + ": " + explain(ctx, err)
		}
	}
	for _, d := range devices {
		if ctx.Err() != nil {
			return res, note, errors.New("it took too long")
		}
		if d.ID == "" || len(d.ID) > 200 || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		res.Devices++
		if d.Name = strings.TrimSpace(d.Name); d.Name == "" {
			d.Name = strings.TrimSpace(d.Model + " " + d.Serial)
		}
		if d.Name = clipBytes(d.Name, 150); d.Name == "" {
			d.Name = "Device " + clipBytes(d.ID, 8)
		}
		old, known := links[d.ID]
		if known && !old.Missing && bytes.Equal(old.Hash, d.hash()) {
			continue
		}
		ci, created := old.CI, false
		if !known {
			if ci, created, err = e.adoptOrCreate(ctx, p, d); err != nil {
				skip(d, err)
				continue
			}
		}
		if !created {
			if err := e.updateFromDevice(ctx, p, ci, d, old.Missing); err != nil {
				skip(d, err)
				continue
			}
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO asset_source_links (source_id, external_id, workspace_id, ci_id, hash) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (source_id, external_id) DO UPDATE SET ci_id=$4, hash=$5, missing=false`, source, d.ID, ws, ci, d.hash()); err != nil {
			skip(d, err)
			continue
		}
		if created {
			res.Created++
		} else {
			res.Updated++
		}
	}
	// Only a full list says a device is gone, and an empty one is more likely a permission problem
	// than a company that gave up all its devices.
	if len(seen) == 0 {
		if len(links) > 0 {
			note = "Microsoft listed no devices at all, so no asset was retired"
		}
		return res, note, nil
	}
	for ext, l := range links {
		if seen[ext] || l.Missing {
			continue
		}
		if retire {
			status := "retired"
			if _, err := e.cmdb.Update(ctx, p, l.CI, cmdb.PatchInput{Status: &status}, 0); err != nil {
				skip(device{Name: ext}, err)
				continue
			}
			res.Retired++
		}
		if _, err := e.pool.Exec(ctx, `UPDATE asset_source_links SET missing=true WHERE source_id=$1 AND external_id=$2`, source, ext); err != nil {
			return res, note, errors.New("progress could not be saved")
		}
	}
	return res, note, nil
}

func explain(ctx context.Context, err error) string {
	e := httpx.Translate(ctx, err)
	msg := e.Detail
	for k, v := range e.Fields {
		msg = k + ": " + v
	}
	return msg
}

// adoptOrCreate finds the asset for a new device. One that people already keep under the same name
// is taken over, unless its serial number says it is another machine or another device owns it.
func (e *eeWorker) adoptOrCreate(ctx context.Context, p *auth.Principal, d device) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := e.pool.QueryRow(ctx, `SELECT c.id FROM cis c WHERE c.workspace_id=$1 AND c.class=$2 AND (c.name=$3 OR ($4 <> '' AND c.attributes->>'serial_number' = $4))
		AND coalesce(nullif(c.attributes->>'serial_number', ''), $4) = $4 AND NOT EXISTS (SELECT 1 FROM asset_source_links l WHERE l.workspace_id = c.workspace_id AND l.ci_id = c.id)
		ORDER BY (c.name=$3) DESC LIMIT 1`, p.WorkspaceID, d.class(), d.Name, d.Serial).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if err != pgx.ErrNoRows {
		return id, false, err
	}
	attrs := d.attributes()
	maps.DeleteFunc(attrs, func(_, v string) bool { return v == "" })
	b, err := json.Marshal(attrs)
	if err != nil {
		return id, false, err
	}
	for _, name := range d.names() {
		ci, err := e.cmdb.Create(ctx, p, cmdb.CreateInput{Class: d.class(), Name: name, Attributes: b})
		if err == nil {
			return ci.ID, true, nil
		}
		if !duplicate(err) {
			return id, false, err
		}
	}
	return id, false, errors.New("other assets already have its name")
}

// names are tried in order: many devices share a name, and an asset's must be unique in its class.
func (d device) names() []string {
	out := []string{d.Name}
	if d.Serial != "" {
		out = append(out, d.Name+" ("+clipBytes(d.Serial, 40)+")")
	}
	return append(out, d.Name+" ("+clipBytes(d.ID, 8)+")")
}

func duplicate(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func (e *eeWorker) updateFromDevice(ctx context.Context, p *auth.Principal, id uuid.UUID, d device, back bool) error {
	for try := 0; ; try++ {
		cur, err := e.cmdb.Get(ctx, p, id)
		if err != nil {
			return err
		}
		attrs := map[string]any{}
		if err := json.Unmarshal(cur.Attributes, &attrs); err != nil {
			return err
		}
		for k, v := range d.attributes() {
			if v == "" {
				delete(attrs, k)
			} else {
				attrs[k] = v
			}
		}
		b, err := json.Marshal(attrs)
		if err != nil {
			return err
		}
		raw := json.RawMessage(b)
		in := cmdb.PatchInput{Attributes: &raw}
		if back && cur.Status == "retired" {
			active := "active"
			in.Status = &active
		}
		for _, name := range d.names() {
			if n := name; n != cur.Name {
				in.Name = &n
			} else {
				in.Name = nil
			}
			if _, err = e.cmdb.Update(ctx, p, id, in, cur.Version); !duplicate(err) {
				break
			}
		}
		var he *httpx.Error
		if errors.As(err, &he) && he.Status == http.StatusPreconditionFailed && try < 3 {
			continue // someone edited it just now: take their change along
		}
		return err
	}
}

// ----------------------------------------------------------- administration

type assetSourceDTO struct {
	ID         uuid.UUID       `json:"id"`
	Name       string          `json:"name"`
	Type       string          `json:"type"`
	TenantID   string          `json:"tenant_id"`
	ClientID   string          `json:"client_id"`
	EveryHours int             `json:"every_hours"`
	Retire     bool            `json:"retire"`
	Active     bool            `json:"active"`
	Running    bool            `json:"running"`
	NextAt     time.Time       `json:"next_at"`
	LastRunAt  *time.Time      `json:"last_run_at"`
	LastOKAt   *time.Time      `json:"last_ok_at"`
	LastError  string          `json:"last_error"`
	LastResult json.RawMessage `json:"last_result"`
	CreatedAt  time.Time       `json:"created_at"`
}

const sourceCols = `id, name, type, tenant_id, client_id, every_hours, retire, active, coalesce(lease_until > now(), false), next_at, last_run_at, last_ok_at, last_error, last_result, created_at`

func (s *Server) listAssetSources(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+sourceCols+` FROM asset_sources WHERE workspace_id=$1 ORDER BY lower(name)`, p.WorkspaceID)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[assetSourceDTO])
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}

var tenantRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{2,99}$`)

// saveAssetSource creates a source, or changes the fields given.
func (s *Server) saveAssetSource(create bool) handler {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		if s.box == nil {
			return httpx.NewError(503, "not_configured", "set PROVOST_SECRET_KEY to store the client secret encrypted")
		}
		var in struct {
			Name       *string `json:"name"`
			Type       *string `json:"type"`
			TenantID   *string `json:"tenant_id"`
			ClientID   *string `json:"client_id"`
			Secret     *string `json:"secret"`
			EveryHours *int    `json:"every_hours"`
			Retire     *bool   `json:"retire"`
			Active     *bool   `json:"active"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if !create {
			var err error
			if id, err = pathUUID(r, "id"); err != nil {
				return err
			}
		}
		var out assetSourceDTO
		err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			d := assetSourceDTO{Type: "intune", EveryHours: 24, Retire: true, Active: true}
			var enc []byte
			if create {
				var n int
				if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM asset_sources WHERE workspace_id=$1`, p.WorkspaceID).Scan(&n); err != nil {
					return err
				}
				if n >= 10 {
					return httpx.Conflict("too_many", "a workspace can have at most 10 asset sources")
				}
			} else {
				err := tx.QueryRow(r.Context(), `SELECT name, type, tenant_id, client_id, every_hours, retire, active, secret_enc FROM asset_sources WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id).
					Scan(&d.Name, &d.Type, &d.TenantID, &d.ClientID, &d.EveryHours, &d.Retire, &d.Active, &enc)
				if err == pgx.ErrNoRows {
					return httpx.NotFound("asset source")
				}
				if err != nil {
					return err
				}
			}
			f := map[string]string{}
			set := func(dst, src *string) {
				if src != nil {
					*dst = strings.TrimSpace(*src)
				}
			}
			set(&d.Name, in.Name)
			set(&d.TenantID, in.TenantID)
			set(&d.ClientID, in.ClientID)
			if in.Type != nil && *in.Type != "intune" {
				f["type"] = "must be intune"
			}
			if in.EveryHours != nil {
				d.EveryHours = *in.EveryHours
			}
			if in.Retire != nil {
				d.Retire = *in.Retire
			}
			if in.Active != nil {
				d.Active = *in.Active
			}
			if d.Name == "" || len(d.Name) > 100 {
				f["name"] = "required, at most 100 characters"
			}
			if !tenantRE.MatchString(d.TenantID) {
				f["tenant_id"] = "required: the directory (tenant) ID from Microsoft Entra"
			}
			if _, err := uuid.Parse(d.ClientID); err != nil {
				f["client_id"] = "required: the application (client) ID from Microsoft Entra"
			}
			if d.EveryHours < 1 || d.EveryHours > 168 {
				f["every_hours"] = "between 1 and 168"
			}
			if in.Secret != nil && *in.Secret != "" {
				if len(*in.Secret) > 500 {
					f["secret"] = "at most 500 characters"
				}
				enc = s.box.Seal([]byte(strings.TrimSpace(*in.Secret)), id[:])
			}
			if len(enc) == 0 {
				f["secret"] = "required"
			}
			if len(f) > 0 {
				return httpx.Invalid(f)
			}
			action, sql := "asset_source.updated", `UPDATE asset_sources SET name=$3, tenant_id=$4, client_id=$5, secret_enc=$6, every_hours=$7, retire=$8, active=$9, failures=0, next_at=now(), last_error='' WHERE workspace_id=$2 AND id=$1`
			if create {
				action, sql = "asset_source.created", `INSERT INTO asset_sources (id, workspace_id, name, type, tenant_id, client_id, secret_enc, every_hours, retire, active) VALUES ($1,$2,$3,'intune',$4,$5,$6,$7,$8,$9)`
			}
			if _, err := tx.Exec(r.Context(), sql, id, p.WorkspaceID, d.Name, d.TenantID, d.ClientID, enc, d.EveryHours, d.Retire, d.Active); err != nil {
				return err
			}
			rows, err := tx.Query(r.Context(), `SELECT `+sourceCols+` FROM asset_sources WHERE id=$1`, id)
			if err != nil {
				return err
			}
			if out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[assetSourceDTO]); err != nil {
				return err
			}
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "asset_source", EntityID: &id,
				Data: map[string]any{"name": d.Name, "tenant_id": d.TenantID, "client_id": d.ClientID, "every_hours": d.EveryHours, "retire": d.Retire, "active": d.Active}})
		})
		if err != nil {
			return err
		}
		status := 200
		if create {
			status = 201
		}
		httpx.WriteJSON(w, status, out)
		return nil
	}
}

// deleteAssetSource stops the sync. The assets stay.
func (s *Server) deleteAssetSource(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	return s.deleteByID(w, r, p, "asset_sources", "asset_source.deleted", "asset_source")
}
