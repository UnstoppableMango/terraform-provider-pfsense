package mock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/unstoppablemango/terraform-provider-pfsense/cmd/gen-config/resources"
)

// hooks change a new object of a model the way pfSense does on create.
var hooks = map[string]func(obj map[string]any){
	"FirewallRule": func(obj map[string]any) { obj["tracker"] = time.Now().Unix() },
}

// Server is a mock pfSense REST API that keeps objects in memory. As in
// pfSense, an object's id is its position among its siblings, so it shifts
// when an earlier one is deleted, and a firewall rule's tracker is the second
// it was created in.
type Server struct {
	*httptest.Server
	mu      sync.Mutex
	objects map[string][]map[string]any
	calls   []string
	// singulars maps a Singular or Singleton endpoint to its resource, and
	// plurals a Plural endpoint to its Singular one.
	singulars map[string]resources.Resource
	plurals   map[string]string
}

// NewServer starts a mock pfSense REST API server that serves the resources.
func NewServer(rs []resources.Resource) *Server {
	s := &Server{
		objects:   map[string][]map[string]any{},
		singulars: map[string]resources.Resource{},
		plurals:   map[string]string{},
	}
	for _, r := range rs {
		s.singulars[r.Path] = r
		if r.Plural != "" {
			s.plurals[r.Plural] = r.Path
		}
	}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, r.Method+" "+r.URL.Path)
		s.serve(w, r)
	}))
	return s
}

// Calls returns the method and path of every request so far, in order.
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Count returns how many objects the server holds at a Singular endpoint.
func (s *Server) Count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects[path])
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	path, query := r.URL.Path, r.URL.Query()
	res, ok := s.singulars[path]
	switch singular, plural := s.plurals[path]; {
	case r.Method == http.MethodPost && path == "/api/v2/auth/jwt":
		writeResponse(w, http.StatusOK, map[string]string{"token": "mock-jwt-token"})
	case plural && r.Method == http.MethodGet:
		writeResponse(w, http.StatusOK, s.list(singular, query))
	case ok && res.Singleton:
		s.singleton(w, r)
	case ok:
		s.singular(w, r)
	default:
		writeResponse(w, http.StatusNotFound, nil)
	}
}

// siblings returns where the objects at path under the parent are held; an
// object's position among them is its id.
func (s *Server) siblings(path, parent string) []int {
	var out []int
	for i, obj := range s.objects[path] {
		if fmt.Sprint(obj["parent_id"]) == parent {
			out = append(out, i)
		}
	}
	return out
}

func view(obj map[string]any, id int) map[string]any {
	out := map[string]any{"id": id}
	for k, v := range obj {
		out[k] = v
	}
	return out
}

// list filters on every query parameter that names a field, exactly or with
// `__contains`, and like pfSense ignores the ones that don't.
func (s *Server) list(path string, query map[string][]string) []map[string]any {
	matches := []map[string]any{}
	parents := map[string]int{}
	for _, obj := range s.objects[path] {
		parent := fmt.Sprint(obj["parent_id"])
		o := view(obj, parents[parent])
		parents[parent]++
		matched := true
		for param, values := range query {
			field, contains := strings.CutSuffix(param, "__contains")
			if v, ok := o[field]; ok && (contains && !strings.Contains(fmt.Sprint(v), values[0]) || !contains && fmt.Sprint(v) != values[0]) {
				matched = false
			}
		}
		if matched {
			matches = append(matches, o)
		}
	}
	return matches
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

func (s *Server) singleton(w http.ResponseWriter, r *http.Request) {
	if len(s.objects[r.URL.Path]) == 0 {
		s.objects[r.URL.Path] = []map[string]any{{}}
	}
	obj := s.objects[r.URL.Path][0]
	if r.Method != http.MethodGet && r.Method != http.MethodPatch {
		writeResponse(w, http.StatusMethodNotAllowed, nil)
		return
	} else if r.Method == http.MethodPatch {
		update := readWrite(w, r)
		if update == nil {
			return
		}
		for k, v := range update {
			obj[k] = v
		}
	}
	writeResponse(w, http.StatusOK, obj)
}

func (s *Server) singular(w http.ResponseWriter, r *http.Request) {
	path, query := r.URL.Path, r.URL.Query()
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		if body = readWrite(w, r); body == nil {
			return
		}
	} else if r.Method == http.MethodDelete && (query.Get("apply") != "true" || query.Get("async") != "false") {
		writeResponse(w, http.StatusBadRequest, nil)
		return
	}
	if r.Method == http.MethodPost {
		if hook := hooks[s.singulars[path].Model]; hook != nil {
			hook(body)
		}
		s.objects[path] = append(s.objects[path], body)
		writeResponse(w, http.StatusOK, view(body, len(s.siblings(path, fmt.Sprint(body["parent_id"])))-1))
		return
	}

	// An existing object is addressed by its id, in the query or the body,
	// under its parent
	id, parent := query.Get("id"), query.Get("parent_id")
	if body != nil {
		id, parent = fmt.Sprint(body["id"]), fmt.Sprint(body["parent_id"])
		delete(body, "id")
	}
	// A top-level object has no parent_id, which siblings compares as "<nil>"
	if parent == "" {
		parent = "<nil>"
	}
	n, err := strconv.Atoi(id)
	siblings := s.siblings(path, parent)
	if err != nil || n < 0 || n >= len(siblings) {
		writeResponse(w, http.StatusNotFound, nil)
		return
	}
	obj := s.objects[path][siblings[n]]
	switch r.Method {
	case http.MethodPatch:
		for k, v := range body {
			obj[k] = v
		}
	case http.MethodDelete:
		s.objects[path] = slices.Delete(s.objects[path], siblings[n], siblings[n]+1)
	}
	writeResponse(w, http.StatusOK, view(obj, n))
}
