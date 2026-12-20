package main

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// Only marked string literals are messages. Keep the English source executable
// on its own (including in JS tests), and quote translations as JSON, never JS.
var scriptMessage = regexp.MustCompile(`/\*t:([a-z0-9_]+)\*/'([^'\n]*)'`)

var localizedModule = regexp.MustCompile(`'\./(writer|pixel|miniere-chat)\.js\?v=[0-9]+`)

func (l locale) scripts() (map[string][]byte, error) {
	scripts := make(map[string][]byte)
	balance, err := files.ReadFile("web/balance.js")
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"app.js", "refresh.js", "controls.js", "story.js", "avatar.js", "pixel.js", "preview.js", "writer.js", "miniere.js", "miniere-chat.js", "chat.js", "chat-ban.js", "chat-images.js", "chat-mentions.js"} {
		src, err := files.ReadFile("web/" + name)
		if err != nil {
			return nil, err
		}
		// Include the shared helper without adding a request.
		if name == "controls.js" || name == "miniere.js" {
			src = append(src, balance...)
		}
		var mismatch error
		src = scriptMessage.ReplaceAllFunc(src, func(match []byte) []byte {
			parts := scriptMessage.FindSubmatch(match)
			key := "script." + string(parts[1])
			if englishText[key] != string(parts[2]) {
				mismatch = fmt.Errorf("%s: check English message %s", name, key)
				return match
			}
			quoted, _ := json.Marshal(l.text(key))
			return quoted
		})
		if mismatch != nil {
			return nil, mismatch
		}
		if l == italian {
			// Carry the document language through module imports too.
			src = localizedModule.ReplaceAll(src, []byte("$0&lang=it"))
		}
		scripts[name] = src
	}
	return scripts, nil
}

func (l locale) manifest() ([]byte, error) {
	src, err := files.ReadFile("web/site.webmanifest")
	if err != nil || l != italian {
		return src, err
	}
	var manifest map[string]json.RawMessage
	if err = json.Unmarshal(src, &manifest); err != nil {
		return nil, err
	}
	var shortcuts []map[string]string
	if err = json.Unmarshal(manifest["shortcuts"], &shortcuts); err != nil {
		return nil, err
	}
	for _, shortcut := range shortcuts {
		switch shortcut["url"] {
		case "/new":
			shortcut["name"] = l.text("title.new")
		case "/replies":
			shortcut["name"] = l.text("title.replies")
		case "/following":
			shortcut["name"] = l.text("title.following")
		case "/submit":
			shortcut["name"] = l.text("layout.submit")
		}
	}
	manifest["lang"], _ = json.Marshal(l.code())
	manifest["description"], _ = json.Marshal(l.text("meta.tagline"))
	manifest["shortcuts"], _ = json.Marshal(shortcuts)
	return json.Marshal(manifest)
}
