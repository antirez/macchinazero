package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/gomodule/redigo/redis"
)

const passkeyLimit = 8
const passkeyFailure = "Passkey verification failed. Please try again."

var changePasskey = script("passkey", "revoke")

func newPasskeyService(host, origin string) (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{
		RPID: host, RPDisplayName: "Macchina Zero", RPOrigins: []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		AttestationPreference:  protocol.PreferNoAttestation,
	})
}

func (q *request) PasskeysEnabled() bool { return q.passkeys != nil }
func (p *page) PasskeyLogin() bool {
	return p.PasskeysEnabled() && p.View == "login" && p.Message == ""
}
func (p *page) CanAddPasskey() bool { return p.PasskeysEnabled() && len(p.Passkeys) < passkeyLimit }

type passkeyInfo struct {
	Label         string
	Created, Used int64
}
type passkeyRecord struct {
	passkeyInfo
	RPID       string
	Credential webauthn.Credential
	previous   string
}

func (k passkeyRecord) ID() string { return digest(string(k.Credential.ID)) }

type passkeyUser struct {
	*account
	rpID    string
	handle  []byte
	records []passkeyRecord
}

func (u *passkeyUser) WebAuthnID() []byte          { return u.handle }
func (u *passkeyUser) WebAuthnName() string        { return u.Name }
func (u *passkeyUser) WebAuthnDisplayName() string { return u.Name }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential {
	keys := make([]webauthn.Credential, 0, len(u.records))
	for _, k := range u.records {
		if u.rpID != "" && k.RPID == u.rpID {
			keys = append(keys, k.Credential)
		}
	}
	return keys
}

func (u *passkeyUser) canConfirm() bool {
	return u.rpID != "" && slices.ContainsFunc(u.records, func(k passkeyRecord) bool { return k.RPID == u.rpID })
}

func (s *app) loadPasskeys(a *account) (*passkeyUser, error) {
	// Opaque to the authenticator and stable across access key changes.
	u := &passkeyUser{account: a, handle: []byte(s.sign("passkey-user", a.Name, num(a.Serial)))}
	if s.passkeys != nil {
		u.rpID = s.passkeys.Config.RPID
	}
	raw, err := redis.StringMap(s.do("HGETALL", s.prefix+"passkeys:"+a.Name))
	if err != nil {
		return nil, err
	}
	for id, data := range raw {
		var k passkeyRecord
		if err := json.Unmarshal([]byte(data), &k); err != nil {
			return nil, err
		}
		if k.ID() != id {
			return nil, bad(passkeyFailure)
		}
		// Earlier records retained the verified registration origin. Never
		// infer a missing RP ID from the site's current configuration.
		if k.RPID == "" {
			var client protocol.CollectedClientData
			if json.Unmarshal(k.Credential.Attestation.ClientDataJSON, &client) == nil {
				if origin, err := url.Parse(client.Origin); err == nil {
					k.RPID = origin.Hostname()
				}
			}
		}
		k.previous = data
		u.records = append(u.records, k)
	}
	slices.SortFunc(u.records, func(a, b passkeyRecord) int {
		if order := cmp.Compare(a.Created, b.Created); order != 0 {
			return order
		}
		return bytes.Compare(a.Credential.ID, b.Credential.ID)
	})
	return u, nil
}

// Bind each one-use challenge to one browser, account, credential set,
// action and exact form values, including the clicked submit button.
// Only the library's session is stored. Form contents never go into Redis.
func (q *request) passkeyChallenge(path string, f url.Values, challenge string) string {
	fields := make(url.Values)
	for k, v := range f {
		if k != "passkey" && k != "key" && k != "csrf" {
			fields[k] = v
		}
	}
	owner := q.origin + "|" + q.CSRF
	if q.User != nil {
		owner += "." + q.viewer() + "." + q.User.generation() + "." + q.User.passkeyVersion
	}
	return q.prefix + "webauthn:" + q.sign("passkey", owner, path+"?"+fields.Encode()+"#"+challenge)
}

func (q *request) sendPasskeyOptions(path string, f url.Values, options any, session *webauthn.SessionData) error {
	data, err := json.Marshal(session)
	if err != nil {
		return err
	}
	if _, err := redis.String(q.do("SET", q.passkeyChallenge(path, f, session.Challenge), data, "EX", 300, "NX")); err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(q.w).Encode(options)
}

func (q *request) takePasskeyChallenge(path string, f url.Values, challenge string) (webauthn.SessionData, error) {
	var session webauthn.SessionData
	data, err := redis.Bytes(q.do("GETDEL", q.passkeyChallenge(path, f, challenge)))
	if err == redis.ErrNil {
		return session, bad(passkeyFailure)
	}
	if err != nil {
		return session, err
	}
	err = json.Unmarshal(data, &session)
	return session, err
}

func (q *request) passkeyOptions(f url.Values) error {
	if q.passkeys == nil {
		return missing()
	}
	path := f.Get("target")
	f.Del("target")
	if q.User == nil {
		if path != "/login" {
			return bad(passkeyFailure)
		}
		options, session, err := q.passkeys.BeginDiscoverableLogin()
		if err != nil {
			return err
		}
		return q.sendPasskeyOptions(path, f, options, session)
	}
	switch path {
	case "/passkeys/add", "/passkeys/manage", "/account/export", "/account/delete", "/rotate", "/logout", "/send", "/founders", "/telegram/unlink", "/telegram/confirm":
	default:
		return bad(passkeyFailure)
	}
	u, err := q.loadPasskeys(q.User)
	if err != nil {
		return err
	}
	if !u.canConfirm() {
		return bad(passkeyFailure)
	}
	options, session, err := q.passkeys.BeginLogin(u)
	if err != nil {
		return err
	}
	return q.sendPasskeyOptions(path, f, options, session)
}

type passkeyUse struct {
	id, previous string
	updated      []byte
}

func (q *request) discoverPasskey(id, handle []byte) (webauthn.User, error) {
	name, err := redis.String(q.do("HGET", q.prefix+"passkey-owners", digest(string(id))))
	if err != nil {
		return nil, err
	}
	a, err := q.lookup(name)
	if err != nil {
		return nil, err
	}
	u, err := q.loadPasskeys(a)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(u.handle, handle) {
		return nil, bad(passkeyFailure)
	}
	return u, nil
}

func (q *request) verifyPasskey(path string, f url.Values) (*account, *passkeyUse, error) {
	if q.passkeys == nil {
		return nil, nil, bad(passkeyFailure)
	}
	response, err := protocol.ParseCredentialRequestResponseBytes([]byte(f.Get("passkey")))
	if err != nil {
		return nil, nil, bad(passkeyFailure)
	}
	session, err := q.takePasskeyChallenge(path, f, response.Response.CollectedClientData.Challenge)
	if err != nil {
		return nil, nil, err
	}
	var u *passkeyUser
	var credential *webauthn.Credential
	if q.User == nil {
		var user webauthn.User
		user, credential, err = q.passkeys.ValidatePasskeyLogin(q.discoverPasskey, session, response)
		if err == nil {
			u = user.(*passkeyUser)
		}
	} else {
		u, err = q.loadPasskeys(q.User)
		if err != nil {
			return nil, nil, err
		}
		credential, err = q.passkeys.ValidateLogin(u, session, response)
	}
	// A synchronized passkey can have independent counters on different
	// devices. Reject a counter rollback on a device-bound credential.
	if err != nil || (credential.Authenticator.CloneWarning && !credential.Flags.BackupEligible) {
		return nil, nil, bad(passkeyFailure)
	}
	for _, k := range u.records {
		if bytes.Equal(k.Credential.ID, credential.ID) {
			k.Credential, k.Used = *credential, q.Now
			data, err := json.Marshal(k)
			return u.account, &passkeyUse{k.ID(), k.previous, data}, err
		}
	}
	return nil, nil, bad(passkeyFailure)
}

func (q *request) passkeyLogin(f url.Values) error {
	user, use, err := q.verifyPasskey("/login", f)
	if err != nil {
		return err
	}
	return q.commitSession(user, use)
}

func (q *request) requireCredential(path string, f url.Values) error {
	if !f.Has("passkey") {
		if !q.User.accepts(strings.TrimSpace(f.Get("key"))) {
			return bad("Incorrect access key.")
		}
		return nil
	}
	u, use, err := q.verifyPasskey(path, f)
	if err != nil {
		return err
	}
	_, err = q.run(changePasskey, "use", u.Name, u.keyHash, u.passkeyVersion,
		digest(q.cookie("session")), use.id, use.previous, use.updated)
	return err
}

func passkeyLabel(f url.Values) (string, error) {
	label := strings.TrimSpace(f.Get("label"))
	if label == "" || !utf8.ValidString(label) || utf8.RuneCountInString(label) > 48 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return "", bad("Give the passkey a name of up to 48 characters.")
	}
	return label, nil
}

// A deletion or a custom name may have taken the next number already.
func (u *passkeyUser) defaultLabel(lang locale) string {
	for n := len(u.records) + 1; ; n++ {
		label := lang.text("passkey.default_name", n)
		if !slices.ContainsFunc(u.records, func(k passkeyRecord) bool { return strings.EqualFold(k.Label, label) }) {
			return label
		}
	}
}

// First prove control of an existing credential. Only then issue a
// registration challenge, which authorizes just this one addition.
func (q *request) beginPasskey(f url.Values) error {
	if q.passkeys == nil {
		return missing()
	}
	if err := q.requireCredential("/passkeys/add", f); err != nil {
		return err
	}
	u, err := q.loadPasskeys(q.User)
	if err != nil {
		return err
	}
	if len(u.records) >= passkeyLimit {
		return bad("Remove a passkey before adding another.")
	}
	options, session, err := q.passkeys.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithExclusions(webauthn.Credentials(u.WebAuthnCredentials()).CredentialDescriptors()))
	if err != nil {
		return err
	}
	return q.sendPasskeyOptions("/passkeys/register", f, options, session)
}

func (q *request) registerPasskey(f url.Values) error {
	if q.passkeys == nil {
		return missing()
	}
	response, err := protocol.ParseCredentialCreationResponseBytes([]byte(f.Get("passkey")))
	if err != nil {
		return bad(passkeyFailure)
	}
	session, err := q.takePasskeyChallenge("/passkeys/register", f, response.Response.CollectedClientData.Challenge)
	if err != nil {
		return err
	}
	u, err := q.loadPasskeys(q.User)
	if err != nil {
		return err
	}
	credential, err := q.passkeys.CreateCredential(u, session, response)
	if err != nil || !bytes.Equal(credential.ID, response.RawID) || len(credential.ID) == 0 || len(credential.ID) > 1023 {
		return bad(passkeyFailure)
	}
	return q.savePasskey("add", passkeyRecord{passkeyInfo: passkeyInfo{Label: u.defaultLabel(q.lang), Created: q.Now},
		RPID: session.RelyingPartyID, Credential: *credential})
}

func (q *request) managePasskey(f url.Values) error {
	if err := q.requireCredential("/passkeys/manage", f); err != nil {
		return err
	}
	u, err := q.loadPasskeys(q.User)
	if err != nil {
		return err
	}
	for _, k := range u.records {
		if k.ID() != f.Get("id") {
			continue
		}
		switch f.Get("op") {
		case "remove":
			return q.savePasskey("remove", k)
		case "rename":
			if k.Label, err = passkeyLabel(f); err != nil {
				return err
			}
			return q.savePasskey("rename", k)
		}
	}
	return bad(passkeyFailure)
}

func (q *request) savePasskey(op string, k passkeyRecord) error {
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if _, err = q.run(changePasskey, op, q.viewer(), q.User.keyHash, q.User.passkeyVersion,
		digest(q.cookie("session")), k.ID(), k.previous, data, passkeyLimit); err != nil {
		return err
	}
	return q.redirect("/account?saved=passkeys#passkeys")
}
