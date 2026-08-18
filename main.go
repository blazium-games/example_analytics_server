package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

const maxBodyBytes = 8 << 20

type Event map[string]any

type Server struct {
	dataDir string
	apiKey  string
	mu      sync.Mutex
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8091", "listen address")
	dataDir := flag.String("data", "analytics_store", "directory for stored events")
	apiKey := flag.String("api-key", "", "optional X-API-Key")
	flag.Parse()
	if *apiKey == "" {
		*apiKey = os.Getenv("ANALYTICS_API_KEY")
	}
	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	s := &Server{dataDir: *dataDir, apiKey: *apiKey}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/v1/events", s.handleEvents)
	log.Printf("analytics server listening on http://%s data=%s", *addr, *dataDir)
	log.Fatal(http.ListenAndServe(*addr, withCORS(mux)))
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) bool {
	if s.apiKey == "" {
		return true
	}
	if r.Header.Get("X-API-Key") != s.apiKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r) {
		return
	}
	switch r.Method {
	case http.MethodPost:
		s.createEvents(w, r)
	case http.MethodGet:
		s.listEvents(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) createEvents(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	events, err := parseEvents(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.storeEvents(events); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "count": len(events)})
}

func parseEvents(body []byte) ([]Event, error) {
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("invalid json")
	}
	switch v := raw.(type) {
	case map[string]any:
		if nested, ok := v["events"]; ok {
			arr, ok := nested.([]any)
			if !ok {
				return nil, fmt.Errorf("events must be an array")
			}
			out := make([]Event, 0, len(arr))
			for _, item := range arr {
				ev, ok := item.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("event must be an object")
				}
				out = append(out, ev)
			}
			return out, nil
		}
		return []Event{v}, nil
	case []any:
		out := make([]Event, 0, len(v))
		for _, item := range v {
			ev, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("event must be an object")
			}
			out = append(out, ev)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected object or array")
	}
}

func stringField(ev Event, key string) string {
	v, ok := ev[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func (s *Server) storeEvents(events []Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range events {
		appID := stringField(ev, "app_id")
		if appID == "" {
			return fmt.Errorf("app_id is required")
		}
		buildID := stringField(ev, "build_id")
		path, err := s.fileFor(appID, buildID)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(f)
		err = enc.Encode(ev)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func safeSegment(value, emptyFallback string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		v = emptyFallback
	}
	if strings.Contains(v, "..") || strings.ContainsAny(v, `/\`) {
		return "", fmt.Errorf("invalid path segment")
	}
	for _, r := range v {
		if r < 32 || !unicode.IsPrint(r) {
			return "", fmt.Errorf("invalid path segment")
		}
	}
	return v, nil
}

func (s *Server) fileFor(appID, buildID string) (string, error) {
	app, err := safeSegment(appID, "")
	if err != nil || app == "" {
		return "", fmt.Errorf("invalid app_id")
	}
	build, err := safeSegment(buildID, "_none")
	if err != nil {
		return "", err
	}
	return filepath.Join(s.dataDir, app, build+".jsonl"), nil
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	appID := strings.TrimSpace(r.URL.Query().Get("app_id"))
	buildID := strings.TrimSpace(r.URL.Query().Get("build_id"))
	anonFilter := strings.TrimSpace(r.URL.Query().Get("anonymous"))
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err == nil && n > 0 {
			limit = n
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	events, err := s.readEvents(appID, buildID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	filtered := make([]Event, 0, len(events))
	for _, ev := range events {
		if anonFilter != "" {
			want := anonFilter == "1" || strings.EqualFold(anonFilter, "true")
			got, _ := ev["anonymous"].(bool)
			if got != want {
				continue
			}
		}
		filtered = append(filtered, ev)
	}
	if len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"events": filtered, "count": len(filtered)})
}

func (s *Server) readEvents(appID, buildID string) ([]Event, error) {
	var files []string
	if appID != "" && buildID != "" {
		path, err := s.fileFor(appID, buildID)
		if err != nil {
			return nil, err
		}
		files = []string{path}
	} else if appID != "" {
		app, err := safeSegment(appID, "")
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(filepath.Join(s.dataDir, app))
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				files = append(files, filepath.Join(s.dataDir, app, e.Name()))
			}
		}
	} else {
		apps, err := os.ReadDir(s.dataDir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		for _, app := range apps {
			if !app.IsDir() {
				continue
			}
			entries, err := os.ReadDir(filepath.Join(s.dataDir, app.Name()))
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
					files = append(files, filepath.Join(s.dataDir, app.Name(), e.Name()))
				}
			}
		}
	}
	out := make([]Event, 0)
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), maxBodyBytes)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var ev Event
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				continue
			}
			out = append(out, ev)
		}
		_ = f.Close()
	}
	return out, nil
}
