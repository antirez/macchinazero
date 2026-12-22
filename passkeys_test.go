package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/gomodule/redigo/redis"
)

// A test authenticator with a discoverable Ed25519 credential. Exercise the
// actual WebAuthn parser, signature checks and Redis state, including replay.
type testPasskey struct {
	id             []byte
	private        ed25519.PrivateKey
	handle, origin string
	verified       bool
}

func (key testPasskey) respond(t *testing.T, challenge string, create bool) string {
	t.Helper()
	encode := base64.RawURLEncoding.EncodeToString
	kind := "webauthn.get"
	flags := protocol.FlagUserPresent
	if key.verified {
		flags |= protocol.FlagUserVerified
	}
	if create {
		kind = "webauthn.create"
		flags |= protocol.FlagAttestedCredentialData
	}
	client, err := json.Marshal(map[string]string{"type": kind, "origin": key.origin, "challenge": challenge})
	must(t, err)
	rp := sha256.Sum256([]byte("example.test"))
	data := append(rp[:], byte(flags), 0, 0, 0, 0)
	result := map[string]string{"clientDataJSON": encode(client)}
	if create {
		public, err := webauthncbor.Marshal(map[int]any{1: 1, 3: -8, -1: 6, -2: []byte(key.private.Public().(ed25519.PublicKey))})
		must(t, err)
		data = append(data, make([]byte, 16)...)
		data = binary.BigEndian.AppendUint16(data, uint16(len(key.id)))
		data = append(data, key.id...)
		data = append(data, public...)
		obj, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})
		must(t, err)
		result["attestationObject"] = encode(obj)
	} else {
		hash := sha256.Sum256(client)
		result["userHandle"] = key.handle
		result["authenticatorData"] = encode(data)
		result["signature"] = encode(ed25519.Sign(key.private, append(data, hash[:]...)))
	}
	out, err := json.Marshal(map[string]any{"id": encode(key.id), "rawId": encode(key.id), "type": "public-key", "response": result})
	must(t, err)
	return string(out)
}

// Carry the actual cookie across requests, including when a login replaces it.
func takeSessionCookie(t *testing.T, q *request) {
	t.Helper()
	q.r = httptest.NewRequest("POST", q.origin+"/account", nil)
	q.r.AddCookie(q.w.(*httptest.ResponseRecorder).Result().Cookies()[0])
	q.w = httptest.NewRecorder()
}

func signedInMember(t *testing.T, s *store, name, key string) *request {
	t.Helper()
	q := authorRequest(t, s, name, time.Now().Unix())
	must(t, q.login(name, key))
	takeSessionCookie(t, q)
	return q
}

func prepareTestPasskey(t *testing.T, q *request, access string) (testPasskey, url.Values) {
	t.Helper()
	q.w = httptest.NewRecorder()
	must(t, q.post("/passkeys/add", url.Values{"key": {access}}))
	var creation protocol.CredentialCreation
	must(t, json.Unmarshal(q.w.(*httptest.ResponseRecorder).Body.Bytes(), &creation))
	options := creation.Response
	if options.RelyingParty.ID != "example.test" || options.AuthenticatorSelection.ResidentKey != protocol.ResidentKeyRequirementRequired || options.AuthenticatorSelection.UserVerification != protocol.VerificationRequired {
		t.Fatal("registration must require a discoverable credential and user verification")
	}
	_, private, err := ed25519.GenerateKey(nil)
	must(t, err)
	key := testPasskey{[]byte(token()), private, options.User.ID.(string), q.origin, true}
	f := url.Values{"passkey": {key.respond(t, options.Challenge.String(), true)}}
	q.w = httptest.NewRecorder()
	return key, f
}

func enrollTestPasskey(t *testing.T, q *request, access string) testPasskey {
	t.Helper()
	key, f := prepareTestPasskey(t, q, access)
	must(t, q.post("/passkeys/register", f))
	refused(t, q.post("/passkeys/register", f))
	var err error
	q.User, err = q.lookup(q.viewer())
	must(t, err)
	if !q.User.HasPasskeys {
		t.Fatal("missing account flag")
	}
	return key
}

func (key testPasskey) assert(t *testing.T, q *request, path string, f url.Values) url.Values {
	t.Helper()
	q.w = httptest.NewRecorder()
	f.Set("target", path)
	must(t, q.post("/passkeys/options", f))
	var assertion protocol.CredentialAssertion
	must(t, json.Unmarshal(q.w.(*httptest.ResponseRecorder).Body.Bytes(), &assertion))
	options := assertion.Response
	if options.UserVerification != protocol.VerificationRequired || (len(options.AllowedCredentials) == 0) != (q.User == nil) {
		t.Fatal("wrong verification or credential scope")
	}
	f.Del("target")
	f.Set("passkey", key.respond(t, options.Challenge.String(), false))
	q.w = httptest.NewRecorder()
	return f
}

func TestPasskeySignIn(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	guest := &request{app: q.app, CSRF: token(), Now: q.Now, r: httptest.NewRequest("POST", "/login", nil)}
	html := getPage(t, q.app, "/login", 200, nil).Body.String()
	if !strings.Contains(html, `autocomplete="username webauthn"`) || !strings.Contains(html, `autocomplete="current-password"`) {
		t.Fatal("missing login fallback or autofill")
	}
	refused(t, q.post("/passkeys/add", url.Values{}))
	key := enrollTestPasskey(t, q, access)
	other := enrollTestPasskey(t, q, access)
	if key.handle != other.handle {
		t.Fatal("one user should have one stable handle")
	}
	for _, change := range []func(*testPasskey){
		func(k *testPasskey) { k.origin = "https://other.example.test" },
		func(k *testPasskey) { k.verified = false },
		func(k *testPasskey) { k.handle = token() },
		func(k *testPasskey) { k.private = other.private },
	} {
		invalid := key
		change(&invalid)
		refused(t, guest.post("/login", invalid.assert(t, guest, "/login", url.Values{})))
	}
	auth := key.assert(t, guest, "/login", url.Values{"next": {"/saved"}})
	different := *guest
	different.CSRF = token()
	refused(t, different.post("/login", auth))
	replay := *guest
	must(t, guest.post("/login", auth))
	refused(t, replay.post("/login", auth))
	w := guest.w.(*httptest.ResponseRecorder)
	if guest.viewer() != "alice" || w.Header().Get("Location") != "/saved" {
		t.Fatal("autofill did not log into the correct account and return to the requested page")
	}
	session := w.Result().Cookies()[0]
	if !strings.Contains(getPage(t, q.app, "/account", 200, session).Body.String(), "Last used") {
		t.Fatal("last use was not recorded")
	}
	// An assertion is usable only with the original operation and form.
	f := key.assert(t, q, "/passkeys/manage", url.Values{"id": {digest(string(other.id))}, "op": {"rename"}, "label": {"USB key"}})
	refused(t, q.post("/account/export", f))
	f.Set("op", "remove")
	refused(t, q.post("/passkeys/manage", f))
	f.Set("op", "rename")
	must(t, q.post("/passkeys/manage", f))
	var err error
	q.User, err = s.lookup(q.viewer())
	must(t, err)
	refused(t, q.post("/passkeys/manage", f))
	// The same key can confirm access-key replacement and still log in afterward.
	must(t, q.post("/rotate", key.assert(t, q, "/rotate", url.Values{})))
	replacement, saved := offeredKey(t, q)
	must(t, q.post("/rotate/confirm", saved))
	refused(t, q.login("alice", access))
	must(t, q.login("alice", replacement))
	guest.User = nil
	must(t, guest.post("/login", key.assert(t, guest, "/login", url.Values{})))
	takeSessionCookie(t, guest)
	must(t, guest.post("/logout", other.assert(t, guest, "/logout", url.Values{"scope": {"all"}})))
	guest.User = nil
	must(t, guest.post("/login", other.assert(t, guest, "/login", url.Values{})))
	takeSessionCookie(t, guest)
	// A removal between validation and session issuance wins.
	replay.User = nil
	u, use, err := replay.verifyPasskey("/login", key.assert(t, &replay, "/login", url.Values{}))
	must(t, err)
	remove := url.Values{"id": {digest(string(key.id))}, "op": {"remove"}}
	must(t, guest.post("/passkeys/manage", key.assert(t, guest, "/passkeys/manage", remove)))
	refused(t, replay.commitSession(u, use))
	refused(t, replay.post("/login", key.assert(t, &replay, "/login", url.Values{})))
	must(t, replay.post("/login", other.assert(t, &replay, "/login", url.Values{})))
}

func TestPasskeyNaming(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	account := func() string {
		return getPage(t, q.app, "/account", 200, q.r.Cookies()[0]).Body.String()
	}
	if html := account(); !strings.Contains(html, `action="/passkeys/add"`) || strings.Contains(html, `name="label"`) {
		t.Fatal("first-time setup should only ask for the current access key")
	}
	key := enrollTestPasskey(t, q, access)
	if !strings.Contains(account(), `name="label" value="Passkey 1"`) {
		t.Fatal("missing editable default name")
	}
	rename := func(name string) error {
		return q.post("/passkeys/manage", url.Values{"key": {access}, "id": {digest(string(key.id))}, "op": {"rename"}, "label": {name}})
	}
	refused(t, rename(""))
	refused(t, rename(strings.Repeat("x", 49)))
	must(t, rename("passkey 2"))
	q = signedInMember(t, s, "alice", access)
	enrollTestPasskey(t, q, access)
	html := account()
	if !strings.Contains(html, `name="label" value="passkey 2"`) || !strings.Contains(html, `name="label" value="Passkey 3"`) {
		t.Fatal("new default name must avoid existing custom names")
	}
}

func TestPasskeyLifecycle(t *testing.T) {
	s := testStore(t)
	access := token()
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "alice", digest(access), token(), "network", "network", 192)
	must(t, err)
	q := authorRequest(t, s, "alice", now)
	must(t, q.login("alice", access))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	takeSessionCookie(t, q)
	for _, want := range []bool{true, false} {
		if strings.Contains(getPage(t, q.app, "/", 200, session).Body.String(), "/account#passkeys") != want {
			t.Fatal("offer passkeys once after registration")
		}
	}
	key := enrollTestPasskey(t, q, access)
	f := key.assert(t, q, "/account/export", url.Values{})
	response, err := protocol.ParseCredentialRequestResponseBytes([]byte(f.Get("passkey")))
	must(t, err)
	challenge := q.passkeyChallenge("/account/export", f, response.Response.CollectedClientData.Challenge)
	ttl, err := redis.Int(s.do("TTL", challenge))
	must(t, err)
	if ttl <= 0 || ttl > 300 {
		t.Fatalf("challenge TTL %d", ttl)
	}
	_, err = s.do("DEL", challenge)
	must(t, err)
	refused(t, q.post("/account/export", f))
	// Recovery revokes every registered credential only at final confirmation.
	enrollTestPasskey(t, q, access)
	_, err = s.do("HSET", s.prefix+"u:alice", "telegram", "linked")
	must(t, err)
	_, err = s.do("SET", s.prefix+"tg:owner:linked", "alice")
	must(t, err)
	_, err = s.run(recovery, "recover", "linked", "proof", "")
	must(t, err)
	_, err = s.run(recovery, "verify", "alice", "proof")
	must(t, err)
	must(t, q.post("/account/export", key.assert(t, q, "/account/export", url.Values{})))
	data := q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(data, "Passkey 1") || !strings.Contains(data, "Passkey 2") ||
		strings.Contains(data, base64.StdEncoding.EncodeToString(key.id)) || strings.Contains(data, "Credential") {
		t.Fatal("export must include passkey names and dates only")
	}
	_, err = s.run(recovery, "reset", "alice", "proof", digest("new"))
	must(t, err)
	checkGone := func() {
		t.Helper()
		count, err := redis.Int(s.do("EXISTS", s.prefix+"passkeys:alice", s.prefix+"passkey-owners"))
		must(t, err)
		if count != 0 {
			t.Fatal("passkey records or reverse index survived")
		}
	}
	checkGone()
	q.User = nil
	refused(t, q.post("/login", key.assert(t, q, "/login", url.Values{})))
	must(t, q.login("alice", "new"))
	takeSessionCookie(t, q)
	enrollTestPasskey(t, q, "new")
	must(t, s.retireAccount(q.User, now, digest(token())))
	checkGone()
}

func TestPasskeyScope(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "http://127.0.0.1:8080")
	must(t, err)
	if strings.Contains(getPage(t, a, "/login", 200, nil).Body.String(), "webauthn") {
		t.Fatal("numeric origin offered passkeys")
	}
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	// Requesting assertion options must never issue enrollment options.
	refused(t, q.post("/passkeys/options", url.Values{"target": {"/passkeys/register"}}))
	key := enrollTestPasskey(t, q, access)
	otherAccess := founder(t, s, "bruno")
	other := signedInMember(t, s, "bruno", otherAccess)
	enrollTestPasskey(t, other, otherAccess)
	refused(t, other.post("/account/export", key.assert(t, other, "/account/export", url.Values{})))
	// A concurrent edit must invalidate enrollment, even if the old
	// request has just finished verification on another worker.
	stale := *q
	original, err := q.loadPasskeys(q.User)
	must(t, err)
	for i := 1; i < passkeyLimit; i++ {
		enrollTestPasskey(t, q, access)
	}
	refused(t, q.post("/passkeys/add", url.Values{"key": {access}}))
	must(t, q.post("/passkeys/manage", url.Values{"key": {access}, "op": {"remove"}, "id": {digest(string(key.id))}}))
	refused(t, stale.savePasskey("add", original.records[0]))
	keys, err := other.loadPasskeys(other.User)
	must(t, err)
	record := keys.records[0]
	// The global credential ID must remain unique across accounts.
	q.User, err = s.lookup("alice")
	must(t, err)
	refused(t, q.savePasskey("add", record))
	owner, err := redis.String(s.do("HGET", s.prefix+"passkey-owners", record.ID()))
	must(t, err)
	if owner != "bruno" {
		t.Fatal("credential was reassigned")
	}
}

func TestPasskeyLoginFallback(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	key := enrollTestPasskey(t, q, access)
	cookie := getPage(t, q.app, "/login", 200, nil).Result().Cookies()[0]
	guest := &request{app: q.app, CSRF: s.sign("form", cookie.Value, ""), Now: q.Now}
	f := key.assert(t, guest, "/login", url.Values{"next": {"/saved"}, "csrf": {guest.CSRF}})
	must(t, q.post("/passkeys/manage", url.Values{"op": {"remove"}, "id": {digest(string(key.id))}, "key": {access}}))
	submit := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", q.origin+"/login", strings.NewReader(f.Encode()))
		r.Header.Set("Origin", q.origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		return w
	}
	w := submit()
	body := w.Body.String()
	if w.Code != 400 || len(w.Result().Cookies()) != 0 || !strings.Contains(body, `name="next" value="/saved"`) ||
		!strings.Contains(body, `autocomplete="current-password"`) || strings.Contains(body, "username webauthn") || strings.Contains(body, "passkeys.js") {
		t.Fatal("a rejected passkey must offer access-key login without immediately prompting again")
	}
	f.Del("passkey")
	f.Set("name", "alice")
	f.Set("key", access)
	if w := submit(); w.Code != 303 || w.Header().Get("Location") != "/saved" {
		t.Fatal("lost destination on fallback")
	}
}

func TestPasskeyRevocationDuringConfirmation(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	t.Run("enrollment after sign out", func(t *testing.T) {
		q := signedInMember(t, s, "alice", access)
		_, registration := prepareTestPasskey(t, q, access)
		// The HTTP handler has loaded the session, then another tab signs out.
		closing := *q
		closing.w = httptest.NewRecorder()
		must(t, closing.post("/logout", url.Values{}))
		refused(t, q.post("/passkeys/register", registration))
	})
	t.Run("rotation after removal", func(t *testing.T) {
		q := signedInMember(t, s, "alice", access)
		key := enrollTestPasskey(t, q, access)
		must(t, q.post("/rotate", key.assert(t, q, "/rotate", url.Values{})))
		_, saved := offeredKey(t, q)
		another := signedInMember(t, s, "alice", access)
		must(t, another.post("/passkeys/manage", url.Values{"op": {"remove"}, "id": {digest(string(key.id))}, "key": {access}}))
		refused(t, q.post("/rotate/confirm", saved))
		must(t, q.login("alice", access))
	})
	t.Run("rotation after sign out", func(t *testing.T) {
		q := signedInMember(t, s, "alice", access)
		key := enrollTestPasskey(t, q, access)
		must(t, q.post("/rotate", key.assert(t, q, "/rotate", url.Values{})))
		_, byPasskey := offeredKey(t, q)
		must(t, q.post("/rotate", url.Values{"key": {access}}))
		_, byKey := offeredKey(t, q)
		closing := *q
		closing.w = httptest.NewRecorder()
		must(t, closing.post("/logout", url.Values{}))
		refused(t, q.post("/rotate/confirm", byPasskey))
		refused(t, q.post("/rotate/confirm", byKey))
		must(t, q.login("alice", access))
	})
}

func TestPasskeyRenewal(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	_, registration := prepareTestPasskey(t, q, access)
	must(t, q.renewSession())
	// The overlap cookie still identifies an active device.
	must(t, q.post("/passkeys/register", registration))
	var err error
	q.User, err = s.lookup("alice")
	must(t, err)
	_, pending := prepareTestPasskey(t, q, access)
	another := signedInMember(t, s, "alice", access)
	must(t, another.post("/logout", url.Values{"scope": {"all"}, "key": {access}}))
	refused(t, q.post("/passkeys/register", pending))
}

func TestPasskeyOriginScope(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	key := enrollTestPasskey(t, q, access)
	cookie := q.r.Cookies()[0]

	// A port change keeps the RP ID, but must not share pending challenges.
	auth := key.assert(t, q, "/account/export", url.Values{})
	changed := *q
	var err error
	changed.app, err = newApp(s, "https://example.test:9443")
	must(t, err)
	refused(t, changed.post("/account/export", auth))
	must(t, q.post("/account/export", auth))

	// A hostname change must not offer old credentials, including the first
	// registration format which kept the verified origin inside attestation.
	changed.app, err = newApp(s, "https://new.example.test")
	must(t, err)
	for _, legacy := range []bool{false, true} {
		if legacy {
			keys, err := q.loadPasskeys(q.User)
			must(t, err)
			k := keys.records[0]
			k.RPID = ""
			data, err := json.Marshal(k)
			must(t, err)
			_, err = s.do("HSET", s.prefix+"passkeys:alice", k.ID(), data)
			must(t, err)
		}
		keys, err := changed.loadPasskeys(q.User)
		must(t, err)
		if len(keys.WebAuthnCredentials()) != 0 || keys.canConfirm() {
			t.Fatal("offered a credential registered on a different domain")
		}
		refused(t, changed.post("/passkeys/options", url.Values{"target": {"/account/export"}}))
		if !strings.Contains(getPage(t, q.app, "/account", 200, cookie).Body.String(), "data-enrolled") {
			t.Fatal("original site lost its passkey")
		}
		body := getPage(t, changed.app, "/account", 200, cookie).Body.String()
		if strings.Contains(body, "data-enrolled") || !strings.Contains(body, digest(string(key.id))) {
			t.Fatal("old credentials should remain removable by access key")
		}
	}
	must(t, changed.post("/passkeys/manage", url.Values{"op": {"remove"}, "key": {access}, "id": {digest(string(key.id))}}))
}

func TestPasskeyRegistrationVerification(t *testing.T) {
	s := testStore(t)
	access := founder(t, s, "alice")
	q := signedInMember(t, s, "alice", access)
	for _, change := range []func(*testPasskey){
		func(k *testPasskey) { k.verified = false },
		func(k *testPasskey) { k.origin = "https://other.example.test" },
	} {
		key, f := prepareTestPasskey(t, q, access)
		response, err := protocol.ParseCredentialCreationResponseBytes([]byte(f.Get("passkey")))
		must(t, err)
		original := f.Get("passkey")
		change(&key)
		f.Set("passkey", key.respond(t, response.Response.CollectedClientData.Challenge, true))
		refused(t, q.post("/passkeys/register", f))
		// Verification failures consume the challenge too.
		f.Set("passkey", original)
		refused(t, q.post("/passkeys/register", f))
	}
}

func TestPasskeyRequestGuards(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	cookie := getPage(t, a, "/login", 200, nil).Result().Cookies()[0]
	csrf := s.sign("form", cookie.Value, "")
	for _, tc := range []struct {
		origin, site, token string
		want                int
	}{
		{a.origin, "same-origin", csrf, 200},
		{"https://other.example.test", "same-site", csrf, 403},
		{a.origin, "cross-site", csrf, 403},
		{a.origin, "same-origin", "", 403},
	} {
		f := url.Values{"target": {"/login"}, "csrf": {tc.token}}
		r := httptest.NewRequest("POST", a.origin+"/passkeys/options", strings.NewReader(f.Encode()))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("options returned %d for %q, %q, want %d and no-store", w.Code, tc.origin, tc.site, tc.want)
		}
	}
}
