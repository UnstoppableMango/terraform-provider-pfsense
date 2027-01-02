package client_test

import (
	"context"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/unstoppablemango/terraform-provider-pfsense/cmd/gen-config/resources"
	"github.com/unstoppablemango/terraform-provider-pfsense/internal/client"
	"github.com/unstoppablemango/terraform-provider-pfsense/mock"
)

var ctx = context.Background()

var (
	alias = client.Spec{Path: "/api/v2/firewall/alias", Plural: "/api/v2/firewall/aliases", Key: []string{"name"}, CreateOnly: []string{"type"}}
	// detail is computed only, so the plan can know it but no write sends it
	aliasAttrs = map[string]schema.Attribute{
		"name":    schema.StringAttribute{Required: true},
		"type":    schema.StringAttribute{Required: true},
		"address": schema.ListAttribute{Optional: true, ElementType: types.StringType},
		"descr":   schema.StringAttribute{Optional: true},
		"detail":  schema.StringAttribute{Computed: true},
	}
	portForward = client.Spec{Path: "/api/v2/firewall/nat/port_forward", Plural: "/api/v2/firewall/nat/port_forwards", Key: []string{"marker"}, Marker: "descr"}
	portAttrs   = map[string]schema.Attribute{
		"target": schema.StringAttribute{Required: true},
		"descr":  schema.StringAttribute{Optional: true},
	}
	mapping = client.Spec{
		Path: "/api/v2/services/dhcp_server/static_mapping", Plural: "/api/v2/services/dhcp_server/static_mappings",
		Key: []string{"parent_id", "mac"}, Sensitive: []string{"secret"},
	}
	mappingAttrs = map[string]schema.Attribute{
		"parent_id": schema.StringAttribute{Required: true},
		"mac":       schema.StringAttribute{Required: true},
		"ipaddr":    schema.StringAttribute{Optional: true},
		"secret":    schema.StringAttribute{Optional: true},
	}
	hostname  = client.Spec{Path: "/api/v2/system/hostname", Singleton: true}
	hostAttrs = map[string]schema.Attribute{"hostname": schema.StringAttribute{Required: true}}
	rule      = client.Spec{Path: "/api/v2/firewall/rule", Plural: "/api/v2/firewall/rules", Key: []string{"tracker"}}
	ruleAttrs = map[string]schema.Attribute{
		"tracker": schema.NumberAttribute{Computed: true},
		"descr":   schema.StringAttribute{Optional: true},
	}
)

// harness drives one resource built by client.NewResource against srv.
type harness struct {
	t      *testing.T
	srv    *mock.Server
	r      resource.Resource
	schema schema.Schema
}

func newHarness(t *testing.T, srv *mock.Server, attrs map[string]schema.Attribute, spec client.Spec) *harness {
	t.Helper()
	r := client.NewResource("test", func(context.Context) schema.Schema {
		return schema.Schema{Attributes: maps.Clone(attrs)}
	}, spec)()
	var sresp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sresp)
	var cresp resource.ConfigureResponse
	r.(resource.ResourceWithConfigure).Configure(ctx, resource.ConfigureRequest{ProviderData: &client.Config{Host: srv.URL}}, &cresp)
	return &harness{t, srv, r, sresp.Schema}
}

// served are the mock's routes for the specs above; the firewall rule's model
// gets the tracker pfSense assigns on create.
var served = []resources.Resource{
	{Model: "FirewallAlias", Spec: resources.Spec{Path: alias.Path, Plural: alias.Plural}},
	{Model: "PortForward", Spec: resources.Spec{Path: portForward.Path, Plural: portForward.Plural}},
	{Model: "DHCPServerStaticMapping", Spec: resources.Spec{Path: mapping.Path, Plural: mapping.Plural}},
	{Model: "SystemHostname", Spec: resources.Spec{Path: hostname.Path, Singleton: true}},
	{Model: "FirewallRule", Spec: resources.Spec{Path: rule.Path, Plural: rule.Plural}},
}

func serve(t *testing.T) *mock.Server {
	srv := mock.NewServer(served)
	t.Cleanup(srv.Close)
	return srv
}

func (h *harness) objType() tftypes.Object {
	return h.schema.Type().TerraformType(ctx).(tftypes.Object)
}

// value is an object of the schema's type holding vals and null elsewhere.
func (h *harness) value(vals map[string]any) tftypes.Value {
	attrs := map[string]tftypes.Value{}
	for name, t := range h.objType().AttributeTypes {
		switch v := vals[name].(type) {
		case nil:
			attrs[name] = tftypes.NewValue(t, nil)
		case tftypes.Value:
			attrs[name] = v
		case []string:
			elems := []tftypes.Value{}
			for _, s := range v {
				elems = append(elems, tftypes.NewValue(tftypes.String, s))
			}
			attrs[name] = tftypes.NewValue(t, elems)
		default:
			attrs[name] = tftypes.NewValue(t, v)
		}
	}
	return tftypes.NewValue(h.objType(), attrs)
}

func (h *harness) plan(v tftypes.Value) tfsdk.Plan   { return tfsdk.Plan{Schema: h.schema, Raw: v} }
func (h *harness) state(v tftypes.Value) tfsdk.State { return tfsdk.State{Schema: h.schema, Raw: v} }

func (h *harness) ok(v tftypes.Value, d diag.Diagnostics) tftypes.Value {
	h.t.Helper()
	if d.HasError() {
		h.t.Fatal(d)
	}
	return v
}

func (h *harness) create(vals map[string]any) (tftypes.Value, diag.Diagnostics) {
	resp := resource.CreateResponse{State: h.state(tftypes.NewValue(h.objType(), nil))}
	h.r.Create(ctx, resource.CreateRequest{Plan: h.plan(h.value(vals))}, &resp)
	return resp.State.Raw, resp.Diagnostics
}

func (h *harness) read(state tftypes.Value) (tftypes.Value, diag.Diagnostics) {
	resp := resource.ReadResponse{State: h.state(state)}
	h.r.Read(ctx, resource.ReadRequest{State: h.state(state)}, &resp)
	return resp.State.Raw, resp.Diagnostics
}

// update plans the prior state with vals changed.
func (h *harness) update(state tftypes.Value, vals map[string]any) (tftypes.Value, diag.Diagnostics) {
	attrs := map[string]any{}
	for name, v := range attributes(state) {
		attrs[name] = v
	}
	maps.Copy(attrs, vals)
	plan := h.value(attrs)
	resp := resource.UpdateResponse{State: h.state(plan)}
	h.r.Update(ctx, resource.UpdateRequest{Plan: h.plan(plan), State: h.state(state)}, &resp)
	return resp.State.Raw, resp.Diagnostics
}

func (h *harness) delete(state tftypes.Value) diag.Diagnostics {
	resp := resource.DeleteResponse{State: h.state(state)}
	h.r.Delete(ctx, resource.DeleteRequest{State: h.state(state)}, &resp)
	return resp.Diagnostics
}

func (h *harness) importState(id string) (tftypes.Value, diag.Diagnostics) {
	resp := resource.ImportStateResponse{State: h.state(tftypes.NewValue(h.objType(), nil))}
	h.r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: id}, &resp)
	return resp.State.Raw, resp.Diagnostics
}

func (h *harness) modifyPlan(state, plan tftypes.Value) resource.ModifyPlanResponse {
	resp := resource.ModifyPlanResponse{Plan: h.plan(plan)}
	h.r.(resource.ResourceWithModifyPlan).ModifyPlan(ctx, resource.ModifyPlanRequest{State: h.state(state), Plan: h.plan(plan)}, &resp)
	return resp
}

// stored returns what the mock holds at a Plural endpoint, bypassing the provider.
func (h *harness) stored(plural string) []map[string]any {
	h.t.Helper()
	resp, err := http.Get(h.srv.URL + plural)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var env struct{ Data []map[string]any }
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		h.t.Fatal(err)
	}
	return env.Data
}

func attributes(v tftypes.Value) map[string]tftypes.Value {
	var attrs map[string]tftypes.Value
	_ = v.As(&attrs)
	return attrs
}

// str returns a string attribute, or "" when it is null.
func str(t *testing.T, v tftypes.Value, name string) string {
	t.Helper()
	var s *string
	if err := attributes(v)[name].As(&s); err != nil {
		t.Fatal(err)
	}
	if s == nil {
		return ""
	}
	return *s
}

func wantError(t *testing.T, d diag.Diagnostics, pattern string) {
	t.Helper()
	if !d.HasError() {
		t.Fatalf("expected an error matching %q", pattern)
	}
	for _, e := range d.Errors() {
		if regexp.MustCompile(pattern).MatchString(e.Detail()) {
			return
		}
	}
	t.Fatalf("no error matches %q: %v", pattern, d)
}

func TestSchema(t *testing.T) {
	srv := serve(t)
	attrs := newHarness(t, srv, portAttrs, portForward).schema.Attributes
	if m, ok := attrs["marker"]; !ok || !m.IsComputed() {
		t.Errorf("a Marker-keyed resource has no computed marker: %v", m)
	}
	if _, ok := newHarness(t, srv, aliasAttrs, alias).schema.Attributes["marker"]; ok {
		t.Error("a resource without a Marker has a marker attribute")
	}
	if !newHarness(t, srv, mappingAttrs, mapping).schema.Attributes["secret"].IsSensitive() {
		t.Error("a Sensitive field is not sensitive")
	}
	if id, ok := newHarness(t, srv, ruleAttrs, client.Spec{Key: []string{"id"}}).schema.Attributes["id"]; !ok || !id.IsComputed() {
		t.Error("a resource keyed by its API id has no computed id")
	}

	var resp resource.MetadataResponse
	newHarness(t, srv, hostAttrs, hostname).r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "pfsense"}, &resp)
	if resp.TypeName != "pfsense_test" {
		t.Errorf("type name is %q", resp.TypeName)
	}
}

func TestCRUD(t *testing.T) {
	h := newHarness(t, serve(t), aliasAttrs, alias)
	state := h.ok(h.create(map[string]any{"name": "web", "type": "host", "address": []string{"10.0.0.1"}, "descr": "first", "detail": "kept"}))
	if got := str(t, state, "descr"); got != "first" {
		t.Errorf("descr is %q after Create", got)
	}
	// pfSense left detail out of its response, so the plan's value stays
	if got := str(t, state, "detail"); got != "kept" {
		t.Errorf("detail is %q after Create", got)
	}
	stored := h.stored(alias.Plural)
	if len(stored) != 1 || stored[0]["name"] != "web" {
		t.Fatalf("the mock holds %v", stored)
	}
	if _, ok := stored[0]["detail"]; ok {
		t.Error("a computed-only attribute was sent")
	}

	state = h.ok(h.update(state, map[string]any{"descr": "second"}))
	if got := str(t, state, "descr"); got != "second" {
		t.Errorf("descr is %q after Update", got)
	}
	if got := h.stored(alias.Plural)[0]["descr"]; got != "second" {
		t.Errorf("the mock holds descr %v after Update", got)
	}

	state = h.ok(h.read(state))
	if got := str(t, state, "descr"); got != "second" {
		t.Errorf("descr is %q after Read", got)
	}

	if d := h.delete(state); d.HasError() {
		t.Fatal(d)
	}
	if n := h.srv.Count(alias.Path); n != 0 {
		t.Fatalf("the mock holds %d aliases after Delete", n)
	}
	if d := h.delete(state); d.HasError() {
		t.Errorf("deleting what is already gone failed: %v", d)
	}
	if state := h.ok(h.read(state)); !state.IsNull() {
		t.Errorf("Read kept an object pfSense no longer holds: %v", state)
	}
}

// An object's API id is its position, so it shifts when an earlier one goes;
// the Lookup finds it again by its Key.
func TestLookupFollowsShiftingIDs(t *testing.T) {
	h := newHarness(t, serve(t), aliasAttrs, alias)
	first := h.ok(h.create(map[string]any{"name": "a", "type": "host"}))
	second := h.ok(h.create(map[string]any{"name": "b", "type": "host", "descr": "b"}))
	if d := h.delete(first); d.HasError() {
		t.Fatal(d)
	}
	second = h.ok(h.update(second, map[string]any{"descr": "moved"}))
	if got := str(t, h.ok(h.read(second)), "descr"); got != "moved" {
		t.Errorf("descr is %q", got)
	}
	if stored := h.stored(alias.Plural); len(stored) != 1 || stored[0]["name"] != "b" {
		t.Errorf("the mock holds %v", stored)
	}
}

func TestLookupRefusesAmbiguousKey(t *testing.T) {
	h := newHarness(t, serve(t), aliasAttrs, alias)
	state := h.ok(h.create(map[string]any{"name": "web", "type": "host"}))
	h.ok(h.create(map[string]any{"name": "web", "type": "host"}))
	_, d := h.read(state)
	wantError(t, d, "2 objects .* have name web, expected 1")
	_, d = h.update(state, map[string]any{"descr": "x"})
	wantError(t, d, "2 objects")
	wantError(t, h.delete(state), "2 objects")
	if n := h.srv.Count(alias.Path); n != 2 {
		t.Errorf("the mock holds %d aliases", n)
	}
}

func TestLookupUnderParent(t *testing.T) {
	h := newHarness(t, serve(t), mappingAttrs, mapping)
	other := h.ok(h.create(map[string]any{"parent_id": "opt1", "mac": "00:11:22:33:44:55", "ipaddr": "10.1.0.10"}))
	state := h.ok(h.create(map[string]any{"parent_id": "lan", "mac": "00:11:22:33:44:55", "ipaddr": "10.0.0.10"}))
	state = h.ok(h.update(state, map[string]any{"ipaddr": "10.0.0.11"}))
	if got := str(t, h.ok(h.read(state)), "ipaddr"); got != "10.0.0.11" {
		t.Errorf("ipaddr is %q", got)
	}
	if got := str(t, h.ok(h.read(other)), "ipaddr"); got != "10.1.0.10" {
		t.Errorf("the mapping under opt1 has ipaddr %q", got)
	}
	if d := h.delete(state); d.HasError() {
		t.Fatal(d)
	}
	if stored := h.stored(mapping.Plural); len(stored) != 1 || stored[0]["parent_id"] != "opt1" {
		t.Errorf("the mock holds %v", stored)
	}
}

func TestMarker(t *testing.T) {
	h := newHarness(t, serve(t), portAttrs, portForward)
	state := h.ok(h.create(map[string]any{"target": "10.0.0.2", "descr": "web"}))
	m := str(t, state, "marker")
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(m) {
		t.Fatalf("marker is %q", m)
	}
	if got := str(t, state, "descr"); got != "web" {
		t.Errorf("descr is %q, expected the Marker stripped", got)
	}
	if got := h.stored(portForward.Plural)[0]["descr"]; got != "web [tf:"+m+"]" {
		t.Errorf("the mock holds descr %v", got)
	}

	// With no descr, the Marker is all pfSense holds and the state has none
	bare := h.ok(h.create(map[string]any{"target": "10.0.0.3"}))
	if got := str(t, bare, "descr"); got != "" {
		t.Errorf("descr is %q", got)
	}
	if got := h.stored(portForward.Plural)[1]["descr"]; got != "[tf:"+str(t, bare, "marker")+"]" {
		t.Errorf("the mock holds descr %v", got)
	}

	state = h.ok(h.update(state, map[string]any{"descr": "https"}))
	if got := str(t, state, "marker"); got != m {
		t.Errorf("Update changed the marker from %s to %s", m, got)
	}
	state = h.ok(h.read(state))
	if str(t, state, "descr") != "https" || str(t, state, "marker") != m {
		t.Errorf("Read gave descr %q marker %q", str(t, state, "descr"), str(t, state, "marker"))
	}

	// Marker-shaped text the user wrote is not the Marker
	if _, d := h.create(map[string]any{"target": "10.0.0.4", "descr": "[tf:" + m + "] copy"}); d.HasError() {
		t.Fatal(d)
	}
	if got := str(t, h.ok(h.read(state)), "descr"); got != "https" {
		t.Errorf("descr is %q", got)
	}
}

func TestSingleton(t *testing.T) {
	h := newHarness(t, serve(t), hostAttrs, hostname)
	state := h.ok(h.create(map[string]any{"hostname": "fw"}))
	state = h.ok(h.update(state, map[string]any{"hostname": "gw"}))
	if got := str(t, h.ok(h.read(state)), "hostname"); got != "gw" {
		t.Errorf("hostname is %q", got)
	}
	before := len(h.srv.Calls())
	if d := h.delete(state); d.HasError() {
		t.Fatal(d)
	}
	if calls := h.srv.Calls()[before:]; len(calls) != 0 {
		t.Errorf("Delete sent %v", calls)
	}
}

func TestUnexpectedResponse(t *testing.T) {
	srv := serve(t)
	h := newHarness(t, srv, aliasAttrs, alias)
	state := h.ok(h.create(map[string]any{"name": "web", "type": "host", "address": []string{"10.0.0.1"}}))
	// A schema that holds address as a string can't take the list pfSense returns
	attrs := maps.Clone(aliasAttrs)
	attrs["address"] = schema.StringAttribute{Optional: true}
	wrong := newHarness(t, srv, attrs, alias)
	_, d := wrong.read(wrong.value(map[string]any{"name": str(t, state, "name"), "type": "host"}))
	wantError(t, d, "unexpected response from pfSense")
}

func TestModifyPlan(t *testing.T) {
	h := newHarness(t, serve(t), aliasAttrs, alias)
	state := h.value(map[string]any{"name": "web", "type": "host", "descr": "first"})
	plan := func(vals map[string]any) tftypes.Value {
		attrs := map[string]any{"name": "web", "type": "host"}
		maps.Copy(attrs, vals)
		return h.value(attrs)
	}
	replaces := func(resp resource.ModifyPlanResponse) []string {
		var out []string
		for _, p := range resp.RequiresReplace {
			out = append(out, p.String())
		}
		return out
	}

	if resp := h.modifyPlan(tftypes.NewValue(h.objType(), nil), plan(nil)); len(resp.RequiresReplace) != 0 {
		t.Errorf("a Create requires replacing %v", replaces(resp))
	}
	if resp := h.modifyPlan(state, plan(map[string]any{"descr": "second"})); len(resp.RequiresReplace) != 0 {
		t.Errorf("changing descr requires replacing %v", replaces(resp))
	}
	if got := replaces(h.modifyPlan(state, plan(map[string]any{"name": "api"}))); !slices.Equal(got, []string{"name"}) {
		t.Errorf("changing the Key requires replacing %v", got)
	}
	if got := replaces(h.modifyPlan(state, plan(map[string]any{"type": "network"}))); !slices.Equal(got, []string{"type"}) {
		t.Errorf("changing a create-only field requires replacing %v", got)
	}

	unknown := plan(map[string]any{"name": tftypes.NewValue(tftypes.String, tftypes.UnknownValue)})
	resp := h.modifyPlan(state, unknown)
	if got := str(t, resp.Plan.Raw, "name"); got != "web" {
		t.Errorf("an unknown Key is planned as %q, expected the state's", got)
	}
	if len(resp.RequiresReplace) != 0 {
		t.Errorf("an unknown Key requires replacing %v", replaces(resp))
	}
}

func TestImportState(t *testing.T) {
	srv := serve(t)
	h := newHarness(t, srv, mappingAttrs, mapping)
	h.ok(h.create(map[string]any{"parent_id": "lan", "mac": "00:11:22:33:44:55", "ipaddr": "10.0.0.10"}))
	state := h.ok(h.importState("lan/00:11:22:33:44:55"))
	if str(t, state, "parent_id") != "lan" || str(t, state, "mac") != "00:11:22:33:44:55" {
		t.Errorf("imported %v", state)
	}
	if got := str(t, h.ok(h.read(state)), "ipaddr"); got != "10.0.0.10" {
		t.Errorf("Read after import gave ipaddr %q", got)
	}
	_, d := h.importState("00:11:22:33:44:55")
	wantError(t, d, "the id is parent_id/mac")

	rules := newHarness(t, srv, ruleAttrs, rule)
	created := rules.ok(rules.create(map[string]any{"descr": "allow"}))
	var n big.Float
	if err := attributes(created)["tracker"].As(&n); err != nil {
		t.Fatal(err)
	}
	tracker := n.Text('f', 0)
	imported := rules.ok(rules.importState(tracker))
	if got := str(t, rules.ok(rules.read(imported)), "descr"); got != "allow" {
		t.Errorf("Read after importing tracker %s gave descr %q", tracker, got)
	}
	_, d = rules.importState("abc")
	wantError(t, d, "tracker is a number, got abc")

	if _, d := newHarness(t, srv, hostAttrs, hostname).importState("anything"); d.HasError() {
		t.Errorf("importing a Singleton failed: %v", d)
	}

	// The Marker of an object pfSense holds is its import id
	ports := newHarness(t, srv, portAttrs, portForward)
	m := str(t, ports.ok(ports.create(map[string]any{"target": "10.0.0.2", "descr": "web"})), "marker")
	if got := str(t, ports.ok(ports.read(ports.ok(ports.importState(m)))), "descr"); got != "web" {
		t.Errorf("Read after importing marker %s gave descr %q", m, got)
	}
}
