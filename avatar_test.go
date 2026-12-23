package main

import (
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAvatarFormat(t *testing.T) {
	first := defaultAvatar("alice")
	if !validAvatar(first) || first != defaultAvatar("alice") || first == defaultAvatar("bob") {
		t.Fatal("unstable default")
	}
	if !validAvatar("c"+strings.Repeat("f", 256)) || !validAvatar("z"+strings.Repeat("e", 256)) {
		t.Fatal("missing palette entry")
	}
	for _, bad := range []string{"", "z" + strings.Repeat("f", 256), "a" + first[1:], first + "0", first[:256], first[:247] + "<script>xx"} {
		if validAvatar(bad) || avatar("alice", bad) != avatar("alice", first) {
			t.Fatalf("unsafe drawing %q", bad)
		}
	}
}

func TestAvatarChanges(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	a, err := newApp(s, "https://example.test")
	must(t, err)
	founder(t, s, "operator")
	_, err = s.run(accounts, "register", now, "alice", digest(token()), token(), "local", "local", 192)
	must(t, err)
	_, err = s.insert(&item{content: content{Title: "Byline"}}, "alice", "", "", now)
	must(t, err)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", a.origin+path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
		return w.Body.String()
	}
	user, err := s.lookup("alice")
	must(t, err)
	q := &request{app: a, User: user, w: httptest.NewRecorder(), Now: now}
	const path = "/account/avatar"
	art := "z" + strings.Repeat("25ae", 64)
	want := string(avatar("alice", art))
	if strings.Contains(get("/"), want) {
		t.Fatal("unexpected initial drawing")
	}
	form := url.Values{"action": {"publish"}, "version": {"0"}, "name": {"operator"}, "art": {"data:image/jpeg;base64,broken"}}
	refused(t, q.post(path, form))
	form.Set("art", art)
	must(t, q.post(path, form))
	if strings.Contains(get("/"), want) {
		t.Fatal("ordinary save evicted guest pages")
	}
	for _, path := range []string{"/item/1/byline", "/u/alice"} {
		if !strings.Contains(get(path), want) {
			t.Error("missing new drawing", path)
		}
	}
	admin, err := s.lookup("operator")
	must(t, err)
	if admin.Avatar != "" {
		t.Fatal("user modified someone else's profile")
	}
	refused(t, q.post(path, form)) // stale tab
	form.Set("version", "1")
	form.Set("art", defaultAvatar("alice"))
	must(t, q.post(path, form))
	if strings.Contains(strings.SplitN(get("/u/alice"), "<h1>", 2)[0], want) {
		t.Fatal("profile retained the previous drawing")
	}
	form.Set("version", "2")
	form.Set("art", art)
	must(t, q.post(path, form))
	lock := url.Values{"action": {"lock"}, "previous": {art}, "name": {"alice"}}
	refused(t, q.post(path, lock))
	_, err = s.run(avatarChange, "lock", "alice", "operator", "", art)
	refused(t, err)
	mod := &request{app: a, User: admin, w: httptest.NewRecorder(), r: httptest.NewRequest("POST", path, nil)}
	lock.Set("previous", defaultAvatar("alice"))
	refused(t, mod.post(path, lock))
	lock.Set("previous", art)
	must(t, mod.post(path, lock))
	if strings.Contains(get("/item/1/byline"), want) {
		t.Fatal("moderated art still visible")
	}
	refused(t, q.post(path, form))
	lock.Set("action", "unlock")
	lock.Set("previous", "")
	must(t, mod.post(path, lock))
	refused(t, q.post(path, form)) // unlocking must not revive the stale editor
	form.Set("version", "5")
	must(t, q.post(path, form))
	balance(t, s, "alice", 38)
}

// Exercise the exact browser modules without adding a frontend toolchain.
func TestPixelArt(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const js = `
		import {readFileSync} from "node:fs";
		import assert from "node:assert/strict";
		const load=name=>import("data:text/javascript;base64,"+readFileSync("web/"+name+".js","base64"));
		const {portrait,subjects}=await load("portraits");
		const {colors,pixelize,decode}=await load("pixel");
		const plain=new Uint8ClampedArray(128*128*4);
		for (const [mode,entries] of [["c",process.argv[1]],["z",process.argv[2]]]) {
			const palette=colors(entries.split(" "));
			for (const subject of subjects) {
				for (let i=0;i<20;i++) {
					const art=portrait(subject,mode);
					assert.equal(art.length,256);
					assert.ok(new Set(art).size>=3);
					assert.ok(art.every(x=>Number.isInteger(x)&&x>=0&&x<palette.length));
				}
			}
			plain.fill(0);
			assert.ok(pixelize(plain,palette,0,1,false).every(x=>x===0));
			plain.fill(255);
			assert.ok(pixelize(plain,palette,0,1,true).every(x=>x===(mode==="c"?1:14)));
		}
		await assert.rejects(decode(new Blob(["<svg xmlns='http://www.w3.org/2000/svg'/>"])), /PNG or JPEG/);
		const bomb=Buffer.from("89504e470d0a1a0a0000000d494844520000800000008000","hex");
		await assert.rejects(decode(new Blob([bomb])), /megapixels/);
	`
	if out, err := exec.Command("node", "--input-type=module", "-e", js, c64, zx).CombinedOutput(); err != nil {
		t.Fatalf("%v: %.600s", err, out)
	}
}
