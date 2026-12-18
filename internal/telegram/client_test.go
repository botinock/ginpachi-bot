package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCommand(t *testing.T) {
	cases := []struct {
		input string
		cmd   string
		args  string
		ok    bool
	}{
		{"/word 猫", "word", "猫", true},
		{"/WORD@ginpachi_bot  猫 ", "word", "猫 ", true},
		{"/help", "help", "", true},
		{"/send_mail line1\nline2", "send_mail", "line1\nline2", true},
		{"hello", "", "", false},
		{"/", "", "", false},
		{"/@bot", "", "", false},
		{"", "", "", false},
	}

	for _, tc := range cases {
		cmd, args, ok := ParseCommand(tc.input)
		if cmd != tc.cmd || args != tc.args || ok != tc.ok {
			t.Errorf("ParseCommand(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.input, cmd, args, ok, tc.cmd, tc.args, tc.ok)
		}
	}
}

func TestEditMessageMediaPhotoMultipart(t *testing.T) {
	var gotPath, gotCT, gotChatID, gotMsgID, gotMedia string
	var gotPhoto []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		gotChatID = r.FormValue("chat_id")
		gotMsgID = r.FormValue("message_id")
		gotMedia = r.FormValue("media")
		f, _, err := r.FormFile("photo")
		if err != nil {
			t.Errorf("FormFile(photo): %v", err)
		} else {
			defer f.Close()
			buf := make([]byte, 16)
			n, _ := f.Read(buf)
			gotPhoto = buf[:n]
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":99}}`))
	}))
	defer srv.Close()

	c := &Client{baseURL: srv.URL, httpClient: srv.Client()}
	err := c.EditMessageMediaPhoto(context.Background(), 42, 99, []byte("JPGDATA"), "image/jpeg", "猫")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/editMessageMedia" {
		t.Errorf("path = %q", gotPath)
	}
	if !strings.HasPrefix(gotCT, "multipart/form-data;") {
		t.Errorf("content-type = %q", gotCT)
	}
	if gotChatID != "42" || gotMsgID != "99" || string(gotPhoto) != "JPGDATA" {
		t.Errorf("unexpected form fields: chat=%q msg=%q photo=%q", gotChatID, gotMsgID, string(gotPhoto))
	}
	var media map[string]string
	if err := json.Unmarshal([]byte(gotMedia), &media); err != nil {
		t.Fatalf("unmarshal media: %v", err)
	}
	if media["media"] != "attach://photo" || media["caption"] != "猫" {
		t.Errorf("unexpected media json: %+v", media)
	}
}
