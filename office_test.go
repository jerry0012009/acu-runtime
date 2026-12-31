package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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

func TestOfficeNativeBridge(t *testing.T) {
	if os.Getenv("ACU_OFFICE_NATIVE_FIXTURE") != "1" {
		t.Skip("requires staged Paseo runtime")
	}
	bridge := officeBridge{}
	root := t.TempDir()
	if err := bridge.start(root, "native-fixture"); err != nil {
		t.Fatal(err)
	}
	defer bridge.close()
	response, err := http.Get(bridge.url + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Paseo UI status: %d", response.StatusCode)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil || !strings.Contains(string(data), "ACU 对话") || !strings.Contains(string(data), "__ACU_RUNTIME_NATIVE__") {
		t.Fatalf("Paseo UI compatibility layer missing: %v", err)
	}
}
