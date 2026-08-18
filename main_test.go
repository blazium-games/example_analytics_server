package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	s := &Server{dataDir: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/v1/events", s.handleEvents)
	return s, httptest.NewServer(withCORS(mux))
}

func TestHealth(t *testing.T) {
	_, srv := testServer(t)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestRejectEmptyAppID(t *testing.T) {
	_, srv := testServer(t)
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/v1/events", "application/json", bytes.NewBufferString(`{"event":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestStoreAndList(t *testing.T) {
	s, srv := testServer(t)
	defer srv.Close()
	body := `{"events":[{"app_id":"analytics-module-test","build_id":"dev-local","anonymous":true,"event":"session_start"},{"app_id":"analytics-module-test","build_id":"dev-local","anonymous":false,"device_uid":"abc","event":"id"}]}`
	resp, err := http.Post(srv.URL+"/v1/events", "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d", resp.StatusCode)
	}
	path := filepath.Join(s.dataDir, "analytics-module-test", "dev-local.jsonl")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	list, err := http.Get(srv.URL + "/v1/events?app_id=analytics-module-test&build_id=dev-local")
	if err != nil {
		t.Fatal(err)
	}
	defer list.Body.Close()
	var out struct {
		Events []Event `json:"events"`
	}
	if err := json.NewDecoder(list.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Events) != 2 {
		t.Fatalf("got %d events", len(out.Events))
	}
	anon, err := http.Get(srv.URL + "/v1/events?app_id=analytics-module-test&anonymous=true")
	if err != nil {
		t.Fatal(err)
	}
	defer anon.Body.Close()
	if err := json.NewDecoder(anon.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Events) != 1 {
		t.Fatalf("anonymous filter got %d", len(out.Events))
	}
}

func TestAPIKey(t *testing.T) {
	s := &Server{dataDir: t.TempDir(), apiKey: "secret"}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/events", s.handleEvents)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/v1/events", "application/json", bytes.NewBufferString(`{"app_id":"x","event":"y"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/events", bytes.NewBufferString(`{"app_id":"x","event":"y"}`))
	req.Header.Set("X-API-Key", "secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
