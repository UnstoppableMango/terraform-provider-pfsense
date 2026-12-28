package mock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	rulePath  = "/api/v2/firewall/rule"
	rulesPath = "/api/v2/firewall/rules"
)

// Server is a mock pfSense REST API that keeps firewall rules in memory. As in
// pfSense, a rule's id is its position, so it shifts when an earlier rule is
// deleted, and its tracker is the second it was created in.
type Server struct {
	*httptest.Server
	mu    sync.Mutex
	rules []map[string]any
	calls []string
}

// NewServer starts a mock pfSense REST API server.
func NewServer() *Server {
	s := &Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+rulePath, s.createRule)
	mux.HandleFunc("GET "+rulePath, s.getRule)
	mux.HandleFunc("PATCH "+rulePath, s.updateRule)
	mux.HandleFunc("DELETE "+rulePath, s.deleteRule)
	mux.HandleFunc("GET "+rulesPath, s.listRules)
	mux.HandleFunc("POST /api/v2/auth/jwt", func(w http.ResponseWriter, _ *http.Request) {
		writeResponse(w, http.StatusOK, map[string]string{"token": "mock-jwt-token"})
	})
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, r.Method+" "+r.URL.Path)
		mux.ServeHTTP(w, r)
	}))
	return s
}

// Calls returns the method and path of every request so far, in order.
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Rules returns how many firewall rules the server holds.
func (s *Server) Rules() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rules)
}

func (s *Server) rule(id int) map[string]any {
	rule := map[string]any{"id": id}
	for k, v := range s.rules[id] {
		rule[k] = v
	}
	return rule
}

// readWrite decodes the body of a write. The mock refuses one that would
// leave a staged write behind.
func readWrite(w http.ResponseWriter, r *http.Request) map[string]any {
	var body map[string]any
	if json.NewDecoder(r.Body).Decode(&body) != nil || body["apply"] != true || body["async"] != false {
		writeResponse(w, http.StatusBadRequest, nil)
		return nil
	}
	delete(body, "apply")
	delete(body, "async")
	return body
}

// ruleID reads the id of an existing rule from the query, or from a body.
func (s *Server) ruleID(w http.ResponseWriter, r *http.Request, body map[string]any) (int, bool) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if n, ok := body["id"].(float64); ok {
		id, err = int(n), nil
	}
	if err != nil {
		writeResponse(w, http.StatusBadRequest, nil)
	} else if id < 0 || id >= len(s.rules) {
		writeResponse(w, http.StatusNotFound, nil)
	}
	return id, err == nil && id >= 0 && id < len(s.rules)
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) {
	rule := readWrite(w, r)
	if rule == nil {
		return
	}
	rule["tracker"] = time.Now().Unix()
	s.rules = append(s.rules, rule)
	writeResponse(w, http.StatusOK, s.rule(len(s.rules)-1))
}

func (s *Server) getRule(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.ruleID(w, r, nil); ok {
		writeResponse(w, http.StatusOK, s.rule(id))
	}
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request) {
	update := readWrite(w, r)
	if update == nil {
		return
	}
	id, ok := s.ruleID(w, r, update)
	if !ok {
		return
	}
	delete(update, "id")
	for k, v := range update {
		s.rules[id][k] = v
	}
	writeResponse(w, http.StatusOK, s.rule(id))
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	if q := r.URL.Query(); q.Get("apply") != "true" || q.Get("async") != "false" {
		writeResponse(w, http.StatusBadRequest, nil)
		return
	}
	if id, ok := s.ruleID(w, r, nil); ok {
		rule := s.rule(id)
		s.rules = slices.Delete(s.rules, id, id+1)
		writeResponse(w, http.StatusOK, rule)
	}
}

// listRules filters on every query parameter that names a field of a rule
// and, like pfSense, ignores the ones that don't.
func (s *Server) listRules(w http.ResponseWriter, r *http.Request) {
	matches := []map[string]any{}
	for id := range s.rules {
		rule := s.rule(id)
		matched := true
		for field, values := range r.URL.Query() {
			if v, ok := rule[field]; ok && fmt.Sprint(v) != values[0] {
				matched = false
			}
		}
		if matched {
			matches = append(matches, rule)
		}
	}
	writeResponse(w, http.StatusOK, matches)
}
