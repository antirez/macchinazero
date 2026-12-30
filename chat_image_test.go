package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestHomeChatImages(t *testing.T) {
	s, now, key := moderatorFixture(t)
	volatile := testStore(t)
	q := authorRequest(t, s, "alice", now)
	q.room = &chatRoom{pool: volatile.primary}
	must(t, q.login("alice", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	_, err := s.do("HSET", s.prefix+"u:alice", "balance", 10)
	must(t, err)
	picture := func(w, h int) []byte {
		var buf bytes.Buffer
		must(t, jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), nil))
		return append(buf.Bytes(), []byte("discard-me")...)
	}
	photo := picture(512, 1024)
	nonce := strings.Repeat("a", 32)
	post := func(status int, csrf, text string, data ...[]byte) chatUpdate {
		t.Helper()
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"op": "send", "csrf": csrf, "text": text, "nonce": nonce, "cost": "3"} {
			must(t, form.WriteField(k, v))
		}
		for _, b := range data {
			f, err := form.CreateFormFile("image", "original.jpg")
			must(t, err)
			_, err = f.Write(b)
			must(t, err)
		}
		must(t, form.Close())
		r := httptest.NewRequest("POST", q.origin+"/chat/sync", &buf)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set("Origin", q.origin)
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		q.ServeHTTP(rec, r)
		if rec.Code != status {
			t.Fatalf("send: got %d, want %d: %.160s", rec.Code, status, rec.Body.String())
		}
		var page chatUpdate
		if status == 200 {
			if rec.Body.Len() > 8192 || strings.Contains(rec.Body.String(), "discard-me") {
				t.Fatal("image data in poll")
			}
			must(t, json.Unmarshal(rec.Body.Bytes(), &page))
		}
		return page
	}
	post(403, "wrong", "", photo)
	post(402, q.CSRF, "", photo)
	grantChatPass(t, s, "alice")
	long := strings.Repeat("a", 481)
	for _, badImage := range [][]byte{[]byte("not an image"), photo[:90], picture(1025, 1), picture(1, 1025), make([]byte, chatUploadLimit)} {
		post(400, q.CSRF, long, badImage)
	}
	post(400, q.CSRF, "", photo, photo)
	post(400, q.CSRF, "without a file")
	balance(t, s, "alice", 10)
	first := post(200, q.CSRF, "", photo)
	retry := post(200, q.CSRF, "", photo)
	if len(first.Lines) != 1 || len(retry.Lines) != 1 || retry.Lines[0] != first.Lines[0] {
		t.Fatal("image retry", retry)
	}
	line := first.Lines[0]
	if line.Name != "alice" || line.Width != 512 || line.Height != 1024 || line.Text != "" {
		t.Fatal(line)
	}
	path := "/chat/image/" + line.ID
	getPage(t, q.app, path, 401, nil)
	getPage(t, q.app, "/chat/image/readers", 404, cookie)
	for suffix, longSide := range map[string]int{"": 288, "?full=1": 1024} {
		w := getPage(t, q.app, path+suffix, 200, cookie)
		if w.Header().Get("Content-Type") != "image/jpeg" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || bytes.Contains(w.Body.Bytes(), []byte("discard-me")) {
			t.Fatal("private JPEG headers or untrusted data")
		}
		cfg, err := jpeg.DecodeConfig(w.Body)
		must(t, err)
		if cfg.Width != longSide/2 || cfg.Height != longSide {
			t.Fatal(cfg)
		}
	}
	if exists, err := redis.Bool(s.do("EXISTS", s.prefix+"chat:"+line.ID)); err != nil || exists {
		t.Fatal("image in persistent store", err)
	}
	balance(t, s, "alice", 10)
	nonce = strings.Repeat("b", 32)
	tiny := picture(40, 28)
	for range 2 {
		v := post(200, q.CSRF, long, tiny)
		if len(v.Lines) != 2 || v.Lines[0].Text != long || v.Lines[0].Width != 40 || v.Lines[0].Height != 28 {
			t.Fatal("paid picture", v)
		}
	}
	balance(t, s, "alice", 7)
	_, err = s.do("SET", s.prefix+"chat-ban:alice", time.Now().Add(time.Hour).UnixMilli(), "EX", 3600)
	must(t, err)
	getPage(t, q.app, path, 403, cookie)
	post(403, q.CSRF, "", photo)
	_, err = s.do("DEL", s.prefix+"chat-ban:alice")
	must(t, err)
	mod := authorRequest(t, s, "operator", now)
	mod.room = q.room
	change := roomRequest(t, mod, "op", "remove", "id", line.ID, "cursor", first.First)
	if changed := change.Lines[len(change.Lines)-1]; !changed.Removed || changed.Width != 0 || changed.Name != "" {
		t.Fatal("removed image metadata", changed)
	}
	getPage(t, q.app, path, 404, cookie)
	getPage(t, q.app, path+"?full=1", 404, cookie)
}
