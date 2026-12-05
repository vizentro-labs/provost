package api_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	"github.com/google/uuid"
	dsig "github.com/russellhaering/goxmldsig"
)

type samlIdP struct {
	idp *saml.IdentityProvider
	srv *httptest.Server
	sps map[string]*saml.EntityDescriptor
}

type spp struct{ f *samlIdP }

func (p spp) GetServiceProvider(_ *http.Request, id string) (*saml.EntityDescriptor, error) {
	if sp, ok := p.f.sps[id]; ok {
		return sp, nil
	}
	return nil, errNotExist
}

var errNotExist = errorString("not found")

type errorString string

func (e errorString) Error() string   { return string(e) }
func (e errorString) Is(t error) bool { return t.Error() == "file does not exist" }

func newSAMLIdP(t *testing.T) *samlIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-idp"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	must(t, err)
	cert, _ := x509.ParseCertificate(der)
	f := &samlIdP{sps: map[string]*saml.EntityDescriptor{}}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mu, _ := url.Parse(f.srv.URL + "/metadata")
	su, _ := url.Parse(f.srv.URL + "/sso")
	f.idp = &saml.IdentityProvider{Key: key, Certificate: cert, MetadataURL: *mu, SSOURL: *su,
		SignatureMethod: dsig.RSASHA256SignatureMethod, ServiceProviderProvider: spp{f}}
	mux.HandleFunc("/metadata", func(w http.ResponseWriter, r *http.Request) {
		b, _ := xml.Marshal(f.idp.Metadata())
		w.Header().Set("Content-Type", "application/xml")
		w.Write(b)
	})
	return f
}

func (f *samlIdP) metadataXML() string {
	b, _ := xml.Marshal(f.idp.Metadata())
	return string(b)
}

// respond plays the IdP: it validates the AuthnRequest from our redirect and returns a signed
// response for a user with the given attributes, as the HTML-form fields the browser would POST.
func (f *samlIdP) respond(t *testing.T, loc string, s saml.Session) (acs, response, relay string) {
	t.Helper()
	req, _ := http.NewRequest("GET", loc, nil)
	ia, err := saml.NewIdpAuthnRequest(f.idp, req)
	must(t, err)
	must(t, ia.Validate())
	s.ID, s.CreateTime, s.ExpireTime, s.Index = uuid.NewString(), time.Now(), time.Now().Add(time.Hour), uuid.NewString()
	must(t, saml.DefaultAssertionMaker{}.MakeAssertion(ia, &s))
	form, err := ia.PostBinding()
	must(t, err)
	return form.URL, form.SAMLResponse, form.RelayState
}

func postACS(acs, response, relay, cookie string) *http.Response {
	form := url.Values{"SAMLResponse": {response}, "RelayState": {relay}}
	req, _ := http.NewRequest("POST", acs, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "provost_sso", Value: cookie})
	}
	res, err := noFollow.Do(req)
	if err != nil {
		panic(err)
	}
	return res
}

func TestSAML(t *testing.T) {
	idp := newSAMLIdP(t)
	tn := newTenant(t)
	domain := "saml-" + uuid.NewString()[:8] + ".test"

	good := map[string]any{"name": "Corp SAML", "type": "saml", "metadata_url": idp.srv.URL + "/metadata", "allowed_domains": []string{domain},
		"group_claim": "eduPersonAffiliation", "role_mappings": map[string]string{"it-admins": "admin"},
		"attribute_mappings": map[string]string{"name": "commonName"}}
	for name, mut := range map[string]map[string]any{
		"no metadata":      {"metadata_url": nil},
		"bad metadata xml": {"metadata_url": nil, "metadata_xml": "<nope/>"},
		"unreachable url":  {"metadata_url": "http://127.0.0.1:1/metadata"},
		"bad attr mapping": {"attribute_mappings": map[string]string{"admin": "x"}},
	} {
		b := map[string]any{}
		for k, v := range good {
			b[k] = v
		}
		b["name"] = name
		for k, v := range mut {
			if v == nil {
				delete(b, k)
			} else {
				b[k] = v
			}
		}
		if r := do("POST", "/api/v1/sso/providers", tn.token, b); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	r := do("POST", "/api/v1/sso/providers", tn.token, good)
	expect(t, r, 201, "")
	var prov struct {
		ID     uuid.UUID
		Issuer string
	}
	r.into(&prov)
	if prov.Issuer != idp.idp.MetadataURL.String() || strings.Contains(string(r.Body), "saml_metadata") {
		t.Fatalf("%s", r.Body)
	}

	// ---- SP metadata for the IdP admin; register the SP with our test IdP like a real admin would
	mr, err := http.Get(tn.server + "/api/v1/auth/saml/" + prov.ID.String() + "/metadata")
	must(t, err)
	var buf strings.Builder
	_, _ = bufCopy(&buf, mr)
	sp, err := samlsp.ParseMetadata([]byte(buf.String()))
	must(t, err)
	idp.sps[sp.EntityID] = sp
	acsURL := sp.SPSSODescriptors[0].AssertionConsumerServices[0].Location
	if !strings.HasSuffix(acsURL, "/api/v1/auth/saml/"+prov.ID.String()+"/acs") || sp.SPSSODescriptors[0].AssertionConsumerServices[0].Binding != saml.HTTPPostBinding {
		t.Fatalf("acs: %s", acsURL)
	}
	// The test server's URL differs from PublicURL; rewrite so the POST reaches it.
	acs := tn.server + "/api/v1/auth/saml/" + prov.ID.String() + "/acs"

	start := func(returnTo string) (loc, cookie string) {
		u := tn.server + "/api/v1/auth/sso/" + prov.ID.String() + "/login"
		if returnTo != "" {
			u += "?return_to=" + url.QueryEscape(returnTo)
		}
		resp, err := noFollow.Get(u)
		must(t, err)
		if resp.StatusCode != 302 {
			t.Fatalf("start: %d", resp.StatusCode)
		}
		for _, c := range resp.Cookies() {
			if c.Name == "provost_sso" {
				cookie = c.Value
			}
		}
		l := resp.Header.Get("Location")
		if !strings.HasPrefix(l, idp.srv.URL+"/sso?") || !strings.Contains(l, "SAMLRequest=") || !strings.Contains(l, "RelayState=") {
			t.Fatalf("redirect: %s", l)
		}
		return l, cookie
	}
	login := func(sess saml.Session, tamper func(resp *string, relay *string, cookie *string)) *http.Response {
		loc, cookie := start("")
		_, response, relay := idp.respond(t, loc, sess)
		if tamper != nil {
			tamper(&response, &relay, &cookie)
		}
		return postACS(acs, response, relay, cookie)
	}
	user := func(sub, email string, groups ...string) saml.Session {
		return saml.Session{NameID: sub, NameIDFormat: "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent", UserEmail: email, UserCommonName: "User " + sub, Groups: groups}
	}
	token := func(cb *http.Response) string {
		var out struct{ Token string }
		defer cb.Body.Close()
		_ = json.NewDecoder(cb.Body).Decode(&out)
		return out.Token
	}
	me := func(tok string) (string, string) {
		var m struct {
			User struct{ Role, Email, Name string }
		}
		do("GET", "/api/v1/me", tok, nil).into(&m)
		return m.User.Role, m.User.Email
	}

	// ---- happy path: JIT provisioning, role from the group attribute
	cb := login(user("sub-1", "alice@"+domain, "it-admins", "staff"), nil)
	tok := token(cb)
	if cb.StatusCode != 200 || tok == "" {
		t.Fatalf("saml login: %d", cb.StatusCode)
	}
	if role, email := me(tok); role != "admin" || email != "alice@"+domain {
		t.Fatalf("role=%s email=%s", role, email)
	}
	tok = token(login(user("sub-2", "bob@"+domain, "staff"), nil))
	if role, _ := me(tok); role != "requester" {
		t.Fatalf("bob role %s", role)
	}
	// Same subject, new email at the IdP: same account.
	var n1, n2 int
	pool.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1`, tn.ws).Scan(&n1)
	login(user("sub-1", "alice2@"+domain, "it-admins"), nil).Body.Close()
	pool.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE workspace_id=$1`, tn.ws).Scan(&n2)
	if n1 != n2 {
		t.Fatalf("re-login must reuse the account: %d -> %d", n1, n2)
	}

	// ---- front-end flow works the same as OIDC (one-time code)
	loc, cookie := start("https://app.example.com/login")
	_, response, relay := idp.respond(t, loc, user("sub-3", "dave@"+domain))
	fe := postACS(acs, response, relay, cookie)
	if fe.StatusCode != 302 || !strings.Contains(fe.Header.Get("Location"), "https://app.example.com/login?code=") {
		t.Fatalf("front-end redirect: %d %s", fe.StatusCode, fe.Header.Get("Location"))
	}

	// ---- refusals
	deny := func(name string, cb *http.Response) {
		t.Helper()
		defer cb.Body.Close()
		if cb.StatusCode != 403 {
			t.Errorf("%s: want 403 got %d", name, cb.StatusCode)
		}
	}
	deny("foreign domain", login(user("x1", "mallory@evil.test"), nil))
	deny("no cookie (login CSRF)", login(user("x2", "x2@"+domain), func(_, _, c *string) { *c = "" }))
	deny("wrong cookie", login(user("x3", "x3@"+domain), func(_, _, c *string) { *c = "other" }))
	deny("unknown relay state", login(user("x4", "x4@"+domain), func(_, rs, c *string) { *rs, *c = "nope", "nope" }))
	deny("tampered assertion", login(user("x5", "x5@"+domain), func(resp, _, _ *string) {
		raw, _ := base64.StdEncoding.DecodeString(*resp)
		*resp = base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(string(raw), "x5@"+domain, "admin@"+domain)))
	}))
	// Unsolicited (IdP-initiated) responses carry no state we issued.
	deny("idp-initiated", func() *http.Response {
		loc, _ := start("")
		_, response, _ := idp.respond(t, loc, user("x6", "x6@"+domain))
		return postACS(acs, response, "", "")
	}())
	// Replay: the same response + state cannot be used twice.
	loc, cookie = start("")
	_, response, relay = idp.respond(t, loc, user("sub-9", "nine@"+domain))
	first := postACS(acs, response, relay, cookie)
	first.Body.Close()
	deny("replay", postACS(acs, response, relay, cookie))
	// A response signed by some other key (same entity id) is rejected.
	rogue := newSAMLIdP(t)
	rogue.idp.MetadataURL = idp.idp.MetadataURL
	rogue.idp.SSOURL = idp.idp.SSOURL
	rogue.sps = idp.sps
	loc, cookie = start("")
	_, response, relay = rogue.respond(t, loc, user("evil", "alice@"+domain, "it-admins"))
	deny("untrusted signer", postACS(acs, response, relay, cookie))
	// State minted for this provider cannot be redeemed at another provider's ACS.
	var other struct{ ID uuid.UUID }
	tn.must201("POST", "/api/v1/sso/providers", tn.token, map[string]any{"name": "Other", "type": "saml", "metadata_xml": idp.metadataXML()}, &other)
	loc, cookie = start("")
	_, response, relay = idp.respond(t, loc, user("sub-x", "x@"+domain))
	deny("cross-provider state", postACS(tn.server+"/api/v1/auth/saml/"+other.ID.String()+"/acs", response, relay, cookie))
	// Deactivated provider ends sign-in; SP metadata is no longer served.
	expect(t, do("PATCH", "/api/v1/sso/providers/"+prov.ID.String(), tn.token, map[string]any{"active": false}), 200, "")
	if resp, _ := noFollow.Get(tn.server + "/api/v1/auth/sso/" + prov.ID.String() + "/login"); resp.StatusCode != 404 {
		t.Fatalf("inactive provider login: %d", resp.StatusCode)
	}
}

func bufCopy(b *strings.Builder, r *http.Response) (int64, error) {
	defer r.Body.Close()
	buf := make([]byte, 4096)
	var n int64
	for {
		k, err := r.Body.Read(buf)
		b.Write(buf[:k])
		n += int64(k)
		if err != nil {
			return n, nil
		}
	}
}
