package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"math"
	"mime/multipart"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func fakeChatFilter(score func(image.Image) float32) *chatFilter {
	return &chatFilter{score: score, slots: make(chan struct{}, chatFilterSlots), wait: time.Minute}
}

func TestChatFilter(t *testing.T) {
	if (*chatFilter)(nil).sensitive(nil) {
		t.Error("blurred without a model")
	}
	for score, want := range map[float32]bool{0: false, chatSensitiveScore - .001: false,
		chatSensitiveScore: true, 1: true, float32(math.NaN()): true} {
		if got := fakeChatFilter(func(image.Image) float32 { return score }).sensitive(nil); got != want {
			t.Errorf("score %v: %v, want %v", score, got, want)
		}
	}
	f := fakeChatFilter(func(image.Image) float32 { panic("broken") })
	for range chatFilterSlots + 1 {
		if !f.sensitive(nil) {
			t.Fatal("panic must blur")
		}
	}
	release := make(chan struct{})
	f = fakeChatFilter(func(image.Image) float32 { <-release; return 0 })
	f.wait = 20 * time.Millisecond
	for range chatFilterSlots + 1 {
		if !f.sensitive(nil) {
			t.Fatal("timeout must blur")
		}
	}
	close(release)
	f.wait = time.Minute
	if f.sensitive(nil) {
		t.Fatal("slots not released")
	}
}

func TestSensitiveChatImages(t *testing.T) {
	s, now, key := moderatorFixture(t)
	volatile := testStore(t)
	q := authorRequest(t, s, "alice", now)
	var score float32
	q.room = &chatRoom{pool: volatile.primary, filter: fakeChatFilter(func(image.Image) float32 { return score })}
	must(t, q.login("alice", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	grantChatPass(t, s, "alice")
	var photo bytes.Buffer
	must(t, jpeg.Encode(&photo, image.NewGray(image.Rect(0, 0, 320, 240)), nil))
	var cursor string
	for i, want := range []bool{false, true} {
		score = []float32{.1234, .8765}[i]
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		for k, v := range map[string]string{"op": "send", "csrf": q.CSRF, "cursor": cursor, "nonce": strings.Repeat(string(rune('a'+i)), 32)} {
			must(t, form.WriteField(k, v))
		}
		w, err := form.CreateFormFile("image", "x.jpg")
		must(t, err)
		_, err = w.Write(photo.Bytes())
		must(t, err)
		must(t, form.Close())
		r := httptest.NewRequest("POST", q.origin+"/chat/sync", &buf)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set("Origin", q.origin)
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		q.ServeHTTP(rec, r)
		if rec.Code != 200 {
			t.Fatalf("picture %d not sent: %d %.160s", i, rec.Code, rec.Body)
		}
		var page chatUpdate
		must(t, json.Unmarshal(rec.Body.Bytes(), &page))
		if len(page.Lines) != 1 || page.Lines[0].Sensitive != want {
			t.Fatalf("picture %d: %+v, want sensitive %v", i, page.Lines, want)
		}
		cursor = page.Cursor
		// Only the flag may reach Redis, never a score.
		fields, err := redis.StringMap(volatile.do("HGETALL", q.prefix+"chat:"+page.Lines[0].ID))
		must(t, err)
		n := 6
		if want {
			n = 7
		}
		if len(fields) != n || (fields["sensitive"] == "1") != want {
			t.Fatalf("picture %d stored %d fields, flag %q", i, len(fields), fields["sensitive"])
		}
	}
	roomRequest(t, q, "op", "send", "text", "ciao")
	history := roomRequest(t, q, "op", "read")
	var flags []bool
	for _, line := range history.Lines {
		flags = append(flags, line.Sensitive)
	}
	if !slices.Equal(flags, []bool{false, true, false}) {
		t.Fatal("history flags", flags)
	}
}
