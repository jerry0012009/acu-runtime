package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfficeBoundary(t *testing.T) {
	h, _ := testServer(t, http.NotFoundHandler())
	for _, c := range []struct {
		token, origin, body string
		code                int
	}{
		{"", "", "{}", 403}, {h.token, "http://outside.invalid", "{}", 403}, {h.token, "", `{"action":"exec"}`, 400}, {h.token, "", `{"action":"send","provider":"unavailable"}`, 400},
	} {
		req := httptest.NewRequest("POST", "http://"+h.host+"/runtime/office", strings.NewReader(c.body))
		req.Header.Set("Origin", c.origin)
		req.Header.Set("X-ACU-Token", c.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.code {
			t.Fatal(w.Code, w.Body)
		}
	}
}

// Opt in only with a disposable home and a local fixture upstream.
func TestOfficeRoundTrip(t *testing.T) {
	if os.Getenv("ACU_OFFICE_FIXTURE") != "1" {
		t.Skip("requires disposable Magpie fixture")
	}
	h, _ := testServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/settings" {
			fmt.Fprint(w, `{"gateway":"http://127.0.0.1:3425"}`)
			return
		}
		fmt.Fprint(w, `{"providers":[{"id":"acu-demo","chat":"https://acu.best/v1","key":{"set":true,"masked":"fixture"},"models":[{"id":"gpt-5.4","on":true},{"id":"claude-sonnet-4-6","on":true}]}]}`)
	}))
	defer h.office.close()
	h.kernel.exe = os.Getenv("ACU_KERNEL_PATH")
	send := func(data string) map[string]any {
		r := httptest.NewRequest("POST", "http://"+h.host+"/runtime/office", strings.NewReader(data))
		r.Header.Set("X-ACU-Token", h.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var v map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v["error"] != nil {
			t.Fatal(w.Code, w.Body)
		}
		return v
	}
	for _, test := range []struct{ engine, model string }{{"codex", "gpt-5.4"}, {"claude", "claude-sonnet-4-6"}} {
		id := ""
		for i := 0; i < 2; i++ {
			v := send(fmt.Sprintf(`{"action":"send","provider":"acu-demo","engine":"%s","model":"acu-demo/%s","id":"%s","text":"LOCAL_CHECK","files":[{"name":"../会议.txt","data":"YWN1"}]}`, test.engine, test.model, id))
			id = v["thread"].(map[string]any)["id"].(string)
			deadline := time.Now().Add(30 * time.Second)
			for {
				v = send(fmt.Sprintf(`{"action":"get","provider":"acu-demo","id":"%s"}`, id))
				if strings.Count(fmt.Sprint(v["messages"]), "ACU_LOCAL_TEST_OK") >= i+1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal(test.engine, v)
				}
				time.Sleep(time.Millisecond * 500)
			}
			t.Log("PASS", test.engine, i+1)
		}
	}
	h.office.close()
	if len(send(`{"action":"list","provider":"acu-demo"}`)["threads"].([]any)) != 2 {
		t.Fatal("lost history")
	}
	home, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(home, "ACURuntime", "office-v1", "*", "work", "*", "附件-*", "1-会议.txt"))
	if len(files) != 4 {
		t.Fatal(files)
	}
}
