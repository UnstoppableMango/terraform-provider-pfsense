package mock_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/unstoppablemango/terraform-provider-pfsense/cmd/gen-config/resources"
	"github.com/unstoppablemango/terraform-provider-pfsense/mock"
)

var served = []resources.Resource{
	{Model: "FirewallRule", Spec: resources.Spec{Path: "/api/v2/firewall/rule", Plural: "/api/v2/firewall/rules"}},
	{Model: "Widget", Spec: resources.Spec{Path: "/api/v2/widget", Plural: "/api/v2/widgets"}},
	{Model: "Hostname", Spec: resources.Spec{Path: "/api/v2/hostname", Singleton: true}},
}

func do(t *testing.T, method, url string, body any) (int, []byte) {
	t.Helper()
	data, _ := json.Marshal(body)
	req, err := http.NewRequest(method, url, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out bytes.Buffer
	_, _ = out.ReadFrom(res.Body)
	return res.StatusCode, out.Bytes()
}

func TestServesDerivedRoutes(t *testing.T) {
	srv := mock.NewServer(served)
	defer srv.Close()
	write := map[string]any{"name": "a", "apply": true, "async": false}

	if code, _ := do(t, http.MethodPost, srv.URL+"/api/v2/widget", write); code != http.StatusOK {
		t.Fatalf("POST widget: %d", code)
	}
	if code, body := do(t, http.MethodGet, srv.URL+"/api/v2/widgets?name=a", nil); code != http.StatusOK || !bytes.Contains(body, []byte(`"name":"a"`)) {
		t.Fatalf("GET widgets: %d %s", code, body)
	}
	if code, _ := do(t, http.MethodPatch, srv.URL+"/api/v2/hostname", write); code != http.StatusOK {
		t.Fatalf("PATCH hostname: %d", code)
	}
	if code, _ := do(t, http.MethodGet, srv.URL+"/api/v2/hostnames", nil); code != http.StatusNotFound {
		t.Fatalf("GET of an undeclared path: %d", code)
	}
	if srv.Count("/api/v2/widget") != 1 {
		t.Fatalf("holds %d widgets", srv.Count("/api/v2/widget"))
	}
}

func TestHooksRunByModel(t *testing.T) {
	srv := mock.NewServer(served)
	defer srv.Close()
	write := map[string]any{"apply": true, "async": false}

	if _, body := do(t, http.MethodPost, srv.URL+"/api/v2/firewall/rule", write); !bytes.Contains(body, []byte(`"tracker"`)) {
		t.Fatalf("firewall rule has no tracker: %s", body)
	}
	if _, body := do(t, http.MethodPost, srv.URL+"/api/v2/widget", write); bytes.Contains(body, []byte(`"tracker"`)) {
		t.Fatalf("widget got a tracker: %s", body)
	}
}
