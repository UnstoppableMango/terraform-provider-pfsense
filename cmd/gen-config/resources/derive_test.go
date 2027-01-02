package resources

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pb33f/libopenapi"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
)

// endpoint is one path of a test spec; its operations all carry the Details
// block, and POST and PATCH send the model's properties.
type endpoint struct {
	path, kind, model, parent string
	methods                   []string
}

func document(t *testing.T, models string, endpoints ...endpoint) *v3.Document {
	t.Helper()
	var b strings.Builder
	b.WriteString("openapi: 3.0.0\ninfo: {title: t, version: '1'}\npaths:\n")
	for _, e := range endpoints {
		fmt.Fprintf(&b, "  %s:\n", e.path)
		for _, m := range e.methods {
			fmt.Fprintf(&b, "    %s:\n      description: '**Endpoint type**: %s<br>**Associated model**: %s<br>**Parent model**: %s<br>'\n", m, e.kind, e.model, e.parent)
			if m == "post" || m == "patch" {
				fmt.Fprintf(&b, "      requestBody: {content: {application/json: {schema: {$ref: '#/components/schemas/%s'}}}}\n", e.model)
			}
			b.WriteString("      responses: {'200': {description: ok}}\n")
		}
	}
	b.WriteString("components:\n  schemas:\n" + models)
	doc, err := libopenapi.NewDocument([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		t.Fatal(err)
	}
	return &model.Model
}

var crud = []string{"get", "post", "patch", "delete"}

const models = `
    Rule: {properties: {tracker: {type: integer}, floating: {type: boolean}}}
    Alias: {properties: {descr: {type: string}, password: {type: string, writeOnly: true}}}
    Server: {properties: {id: {type: string}, staticmap: {type: array, items: {allOf: [{$ref: '#/components/schemas/Mapping'}]}}}}
    Mapping: {properties: {parent_id: {type: string}, mac: {type: string}}}
    Hostname: {properties: {hostname: {type: string}}}
    Version: {properties: {version: {type: string}}}
    TimeServer: {properties: {timestamp: {type: string}}}
    Reboot: {properties: {}}
`

func TestDerive(t *testing.T) {
	doc := document(t, models,
		endpoint{"/api/v2/firewall/rule", "Singular", "Rule", "None", crud},
		endpoint{"/api/v2/firewall/rules", "Plural", "Rule", "None", []string{"get", "put"}},
		endpoint{"/api/v2/firewall/alias", "Singular", "Alias", "None", crud},
		endpoint{"/api/v2/firewall/aliases", "Plural", "Alias", "None", []string{"get"}},
		endpoint{"/api/v2/dhcp/server", "Singular", "Server", "None", crud},
		endpoint{"/api/v2/dhcp/servers", "Plural", "Server", "None", []string{"get"}},
		endpoint{"/api/v2/dhcp/server/static_mapping", "Singular", "Mapping", "Server", crud},
		endpoint{"/api/v2/dhcp/server/static_mappings", "Plural", "Mapping", "Server", []string{"get"}},
		endpoint{"/api/v2/system/hostname", "Singular", "Hostname", "None", []string{"get", "patch"}},
		endpoint{"/api/v2/system/version", "Singular", "Version", "None", []string{"get", "patch"}},
		endpoint{"/api/v2/ntp/time_server", "Singular", "TimeServer", "None", crud},
		endpoint{"/api/v2/ntp/time_servers", "Plural", "TimeServer", "None", []string{"get"}},
		endpoint{"/api/v2/diagnostics/reboot", "Singular", "Reboot", "None", []string{"post"}},
	)
	declared := map[string]Declaration{
		"Rule":    {Key: []string{"tracker"}, CreateOnly: []string{"floating"}, CreateInterval: time.Second},
		"Server":  {Key: []string{"id"}},
		"Mapping": {Key: []string{"mac"}},
		"Version": {Excluded: true},
	}

	got, unkeyed, err := Derive(doc, declared)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(unkeyed, []string{"TimeServer"}) {
		t.Errorf("Derive() unkeyed = %v, want [TimeServer]", unkeyed)
	}

	want := []Resource{
		{Name: "dhcp_server", Model: "Server", Children: []string{"staticmap"}, Spec: Spec{
			Path: "/api/v2/dhcp/server", Plural: "/api/v2/dhcp/servers", Key: []string{"id"},
		}},
		{Name: "dhcp_server_static_mapping", Model: "Mapping", Spec: Spec{
			Path: "/api/v2/dhcp/server/static_mapping", Plural: "/api/v2/dhcp/server/static_mappings", Key: []string{"parent_id", "mac"},
		}},
		{Name: "firewall_alias", Model: "Alias", Spec: Spec{
			Path: "/api/v2/firewall/alias", Plural: "/api/v2/firewall/aliases", Key: []string{"marker"}, Marker: "descr", Sensitive: []string{"password"},
		}},
		{Name: "firewall_rule", Model: "Rule", Spec: Spec{
			Path: "/api/v2/firewall/rule", Plural: "/api/v2/firewall/rules", Key: []string{"tracker"}, CreateOnly: []string{"floating"}, CreateInterval: time.Second,
		}},
		{Name: "system_hostname", Model: "Hostname", Spec: Spec{Path: "/api/v2/system/hostname", Singleton: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Derive() =\n%#v\nwant\n%#v", got, want)
	}
}

func TestDeriveFailsWithoutDetails(t *testing.T) {
	doc := document(t, models, endpoint{"/api/v2/firewall/rule", "Singular", "Rule", "None", crud})
	doc.Paths.PathItems.GetOrZero("/api/v2/firewall/rule").Get.Description = "Reads a rule."

	if _, _, err := Derive(doc, nil); err == nil || !strings.Contains(err.Error(), "GET /api/v2/firewall/rule") {
		t.Errorf("Derive() error = %v, want one naming GET /api/v2/firewall/rule", err)
	}
}
