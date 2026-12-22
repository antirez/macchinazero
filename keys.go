package main

import (
	"net/url"
	"strings"
)

type keyOffer struct {
	Action, Name, Key, Confirmation string
}

// Always deliver the key before installing it. A failed render or lost
// response leaves the old key usable. Once confirmed, even a failed login
// cannot strand the member without a copy of the active key.
func (q *request) offerKey(action, name, key, proof string) error {
	data := name + "." + digest(key) + "." + proof
	confirmation := data + "." + q.issue(action+"-confirm", q.CSRF+"."+data, q.Now)
	title := q.lang.text("title.save_your_new_access_key")
	if action == "join" {
		title = q.lang.text("title.save_your_access_key")
	}
	return q.render(200, &page{request: q, Title: title,
		Offer: &keyOffer{Action: action, Name: name, Key: key, Confirmation: confirmation}})
}

// The form returns only the digest. Authenticate the purpose, browser,
// username, digest and proof together, then recheck the proof in Redis.
func (q *request) confirmKey(action string, f url.Values) error {
	if f.Get("saved") != "yes" {
		return bad("Save your access key and check the box to continue.")
	}
	parts := strings.SplitN(f.Get("confirmation"), ".", 4)
	if len(parts) != 4 {
		return bad("Invalid confirmation. Please start again.")
	}
	data := strings.Join(parts[:3], ".")
	if _, ok := q.check(parts[3], action+"-confirm", q.CSRF+"."+data, q.Now, 900); !ok {
		return bad("Confirmation expired. Start again to get a new key.")
	}
	name, keyHash, proof := parts[0], parts[1], parts[2]
	var err error
	next := "/account"
	switch action {
	case "join":
		if len(f["accept"]) != 1 || f.Get("accept") != "v2" {
			return bad("Review and accept the comment rules to join.")
		}
		if reservedUsername(name) {
			return bad("That username is reserved.")
		}
		id, rounds, ok := strings.Cut(proof, ":")
		if !ok {
			rounds = "96" // A confirmation issued before the network pricing change.
		}
		daily := q.sign("welcome-network", "", q.networkPrefix())
		_, err = q.run(accounts, "register", q.Now, name, keyHash, id, q.signupNetwork(), daily, rounds, q.retiredID(name))
		next = "/"
	case "rotate":
		generation, version, viaPasskey := strings.Cut(proof, ":")
		if q.viewer() != name || q.User.generation() != generation {
			return bad("Your access key changed. Sign in again.")
		}
		args := []any{"rotate", q.Now, name, q.User.keyHash, keyHash, digest(q.cookie("session"))}
		if viaPasskey {
			args = append(args, version)
		}
		_, err = q.run(accounts, args...)
	case "recover":
		_, err = q.run(recovery, "reset", name, proof, keyHash)
	default:
		return missing()
	}
	if err != nil {
		return err
	}
	if err := q.startSession(&account{Name: name, keyHash: keyHash}); err != nil {
		return err
	}
	return q.redirect(next)
}
