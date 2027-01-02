// Package client is the code every generated resource shares: the pfSense REST
// client, and the mapping between Terraform values and JSON bodies.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Config holds connection details for the pfSense REST API.
type Config struct {
	Host     string
	Username string
	Password string
	HTTP     *http.Client

	// mu serializes every operation, so no other resource's write can shift an
	// API id between a Lookup and the call that uses it.
	mu         sync.Mutex
	token      string
	lastCreate time.Time
}

// Spec mirrors resources.Spec in cmd/gen-config, which documents the fields.
type Spec struct {
	Path, Plural   string
	Key            []string
	Marker         string
	Singleton      bool
	Async          bool
	CreateOnly     []string
	Sensitive      []string
	CreateInterval time.Duration
}

// marker matches the Marker the provider appends to a description (ADR 0001).
// It is anchored to the end, so marker-shaped text the user wrote survives.
var marker = regexp.MustCompile(` ?\[tf:([0-9a-f]{12})\]$`)

func markerOf(v any) string {
	if m := marker.FindStringSubmatch(fmt.Sprint(v)); m != nil {
		return m[1]
	}
	return ""
}

func withMarker(v any, m string) string {
	if descr, _ := v.(string); descr != "" {
		return descr + " [tf:" + m + "]"
	}
	return "[tf:" + m + "]"
}

type envelope struct {
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func (c *Config) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// GetJWT exchanges username/password for a JWT from the pfSense auth endpoint.
func (c *Config) GetJWT(ctx context.Context) (string, error) {
	body, err := json.Marshal(map[string]string{"username": c.Username, "password": c.Password})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Host+"/api/v2/auth/jwt", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil || resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("auth failed: %s", resp.Status)
	}
	data, _ := env.Data.(map[string]any)
	token, _ := data["token"].(string)
	if token == "" {
		return "", fmt.Errorf("auth failed: empty token in response")
	}
	return token, nil
}

// do sends one request and returns the `data` of the response. Only a non-2xx
// status counts as a failure.
func (c *Config) do(ctx context.Context, method, endpoint string, query url.Values, body map[string]any) (any, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	for retried := false; ; retried = true {
		if c.token == "" {
			token, err := c.GetJWT(ctx)
			if err != nil {
				return nil, err
			}
			c.token = token
		}
		req, err := http.NewRequestWithContext(ctx, method, c.Host+endpoint+"?"+query.Encode(), bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, err
		}
		var env envelope
		dec := json.NewDecoder(resp.Body)
		dec.UseNumber()
		err = dec.Decode(&env)
		resp.Body.Close()
		// The token expires during a long apply
		if resp.StatusCode == http.StatusUnauthorized && !retried {
			c.token = ""
			continue
		}
		if resp.StatusCode/100 != 2 {
			return nil, fmt.Errorf("%s %s: %s: %s", method, endpoint, resp.Status, env.Message)
		}
		return env.Data, err
	}
}

// lookup resolves a Key to the objects that hold it now. pfSense ignores a
// filter it doesn't know and returns every object, so each result is checked.
func (c *Config) lookup(ctx context.Context, s Spec, key []string) ([]map[string]any, error) {
	query := url.Values{}
	for i, name := range s.Key {
		if name == "marker" {
			query.Set(s.Marker+"__contains", "[tf:"+key[i]+"]")
		} else {
			query.Set(name, key[i])
		}
	}
	data, err := c.do(ctx, http.MethodGet, s.Plural, query, nil)
	var found []map[string]any
	list, _ := data.([]any)
	for _, v := range list {
		obj, _ := v.(map[string]any)
		matches := obj != nil
		for i, name := range s.Key {
			got := fmt.Sprint(obj[name])
			if name == "marker" {
				got = markerOf(obj[s.Marker])
			}
			matches = matches && got == key[i]
		}
		if matches {
			found = append(found, obj)
		}
	}
	return found, err
}

// lookupOne is the Lookup before a write, which has to match exactly one object.
func (c *Config) lookupOne(ctx context.Context, s Spec, key []string) (map[string]any, error) {
	found, err := c.lookup(ctx, s, key)
	if err == nil && len(found) != 1 {
		err = s.ambiguous(found, key)
	}
	if err != nil {
		return nil, err
	}
	return found[0], nil
}

func (s Spec) ambiguous(found []map[string]any, key []string) error {
	return fmt.Errorf("%d objects at %s have %s %s, expected 1", len(found), s.Plural, strings.Join(s.Key, "/"), strings.Join(key, "/"))
}

// ids addresses the object found by a Lookup in a singular GET or DELETE.
func (s Spec) ids(found map[string]any, key []string) url.Values {
	query := url.Values{"id": {fmt.Sprint(found["id"])}}
	if s.Key[0] == "parent_id" {
		query.Set("parent_id", key[0])
	}
	return query
}

func attributes(v tftypes.Value) map[string]tftypes.Value {
	var attrs map[string]tftypes.Value
	_ = v.As(&attrs)
	return attrs
}

func key(s Spec, v tftypes.Value) []string {
	attrs := attributes(v)
	out := make([]string, len(s.Key))
	for i, name := range s.Key {
		out[i] = fmt.Sprint(toJSON(attrs[name]))
	}
	return out
}

func toJSON(v tftypes.Value) any {
	if v.IsNull() || !v.IsKnown() {
		return nil
	}
	var (
		str   string
		flag  bool
		num   big.Float
		attrs map[string]tftypes.Value
		elems []tftypes.Value
	)
	switch {
	case v.As(&str) == nil:
		return str
	case v.As(&flag) == nil:
		return flag
	case v.As(&num) == nil:
		if i, accuracy := num.Int64(); accuracy == big.Exact {
			return i
		}
		f, _ := num.Float64()
		return f
	case v.As(&attrs) == nil:
		out := map[string]any{}
		for name, attr := range attrs {
			out[name] = toJSON(attr)
		}
		return out
	}
	_ = v.As(&elems)
	out := make([]any, len(elems))
	for i, elem := range elems {
		out[i] = toJSON(elem)
	}
	return out
}

// fromJSON panics when pfSense returns a value of another type than the spec
// declares; setState turns that into an error.
func fromJSON(t tftypes.Type, v any) tftypes.Value {
	switch v := v.(type) {
	case json.Number:
		// pfSense returns a numeric parent_id, which the schema holds as a string
		if t.Is(tftypes.String) {
			return tftypes.NewValue(t, v.String())
		}
		f, _, _ := big.ParseFloat(v.String(), 10, 512, big.ToNearestEven)
		return tftypes.NewValue(t, f)
	case []any:
		elems := make([]tftypes.Value, len(v))
		for i := range v {
			switch t := t.(type) {
			case tftypes.List:
				elems[i] = fromJSON(t.ElementType, v[i])
			case tftypes.Set:
				elems[i] = fromJSON(t.ElementType, v[i])
			}
		}
		return tftypes.NewValue(t, elems)
	case map[string]any:
		attrs := map[string]tftypes.Value{}
		switch t := t.(type) {
		case tftypes.Object:
			for name, attrType := range t.AttributeTypes {
				attrs[name] = fromJSON(attrType, v[name])
			}
		case tftypes.Map:
			for name := range v {
				attrs[name] = fromJSON(t.ElementType, v[name])
			}
		}
		return tftypes.NewValue(t, attrs)
	}
	return tftypes.NewValue(t, v)
}

// setState saves a pfSense object as the resource's state. A field pfSense
// left out, as it does a write-only one, keeps the value prior holds. The
// Marker moves from its field to the `marker` attribute.
func (s Spec) setState(ctx context.Context, data any, prior tftypes.Value, state *tfsdk.State) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("unexpected response from pfSense: %v", r)
		}
	}()
	obj, _ := data.(map[string]any)
	if descr, ok := obj[s.Marker].(string); ok && s.Marker != "" {
		obj["marker"] = markerOf(descr)
		if obj[s.Marker] = marker.ReplaceAllString(descr, ""); obj[s.Marker] == "" {
			delete(obj, s.Marker)
		}
	}
	old := attributes(prior)
	objType := state.Schema.Type().TerraformType(ctx).(tftypes.Object)
	attrs := map[string]tftypes.Value{}
	for name, t := range objType.AttributeTypes {
		if v, ok := obj[name]; ok {
			attrs[name] = fromJSON(t, v)
		} else if p, ok := old[name]; ok && p.IsKnown() {
			attrs[name] = p
		} else {
			attrs[name] = tftypes.NewValue(t, nil)
		}
	}
	state.Raw = tftypes.NewValue(objType, attrs)
	return nil
}

// body is the JSON of a write: every attribute the user can set and the plan
// knows, the Marker m, and the flags that make pfSense apply the change
// before it answers.
func (s Spec) body(plan tfsdk.Plan, m string) map[string]any {
	out := map[string]any{"apply": true, "async": s.Async}
	attrs := attributes(plan.Raw)
	for name, attr := range plan.Schema.GetAttributes() {
		if v := toJSON(attrs[name]); v != nil && (attr.IsRequired() || attr.IsOptional()) {
			out[name] = v
		}
	}
	if s.Marker != "" {
		out[s.Marker] = withMarker(out[s.Marker], m)
	}
	return out
}

type generated struct {
	name   string
	schema func(context.Context) schema.Schema
	spec   Spec
	client *Config
}

var (
	_ resource.ResourceWithConfigure   = (*generated)(nil)
	_ resource.ResourceWithModifyPlan  = (*generated)(nil)
	_ resource.ResourceWithImportState = (*generated)(nil)
)

// NewResource returns the constructor of a resource backed by the endpoints in spec.
func NewResource(name string, schema func(context.Context) schema.Schema, spec Spec) func() resource.Resource {
	return func() resource.Resource {
		return &generated{name: name, schema: schema, spec: spec}
	}
}

func (r *generated) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.name
}

// Schema adds the attributes the spec has no field for: the Marker, and the
// API id of a resource keyed by it.
func (r *generated) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema(ctx)
	if r.spec.Marker != "" {
		resp.Schema.Attributes["marker"] = schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "The tag the provider appends to `" + r.spec.Marker + "` to find this object again.",
		}
	}
	if r.spec.Key != nil && r.spec.Key[0] == "id" {
		resp.Schema.Attributes["id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "The API id pfSense assigned."}
	}
	for _, name := range r.spec.Sensitive {
		if attr, ok := resp.Schema.Attributes[name].(schema.StringAttribute); ok {
			attr.Sensitive = true
			resp.Schema.Attributes[name] = attr
		}
	}
}

func (r *generated) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*Config)
}

func (r *generated) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.client.mu.Lock()
	defer r.client.mu.Unlock()
	if r.spec.Singleton {
		r.write(ctx, req.Plan, "", nil, &resp.State, &resp.Diagnostics, "Creating ")
		return
	}
	m := make([]byte, 6)
	_, _ = rand.Read(m)
	time.Sleep(r.spec.CreateInterval - time.Since(r.client.lastCreate))
	data, err := r.client.do(ctx, http.MethodPost, r.spec.Path, nil, r.spec.body(req.Plan, hex.EncodeToString(m)))
	r.client.lastCreate = time.Now()
	if err == nil {
		err = r.spec.setState(ctx, data, req.Plan.Raw, &resp.State)
	}
	if err != nil {
		resp.Diagnostics.AddError("Creating "+r.name, err.Error())
	}
}

// write PATCHes the plan to the object with the API id id, or to the
// Singleton when id is nil.
func (r *generated) write(ctx context.Context, plan tfsdk.Plan, m string, id any, state *tfsdk.State, diags *diag.Diagnostics, verb string) {
	patch := r.spec.body(plan, m)
	if id != nil {
		patch["id"] = id
	}
	data, err := r.client.do(ctx, http.MethodPatch, r.spec.Path, nil, patch)
	if err == nil {
		err = r.spec.setState(ctx, data, plan.Raw, state)
	}
	if err != nil {
		diags.AddError(verb+r.name, err.Error())
	}
}

func (r *generated) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	r.client.mu.Lock()
	defer r.client.mu.Unlock()
	var (
		data any
		err  error
	)
	if r.spec.Singleton {
		data, err = r.client.do(ctx, http.MethodGet, r.spec.Path, nil, nil)
	} else {
		k := key(r.spec, req.State.Raw)
		var found []map[string]any
		found, err = r.client.lookup(ctx, r.spec, k)
		switch {
		case err != nil:
		case len(found) == 0:
			resp.State.RemoveResource(ctx)
			return
		case len(found) > 1:
			err = r.spec.ambiguous(found, k)
		default:
			data, err = r.client.do(ctx, http.MethodGet, r.spec.Path, r.spec.ids(found[0], k), nil)
		}
	}
	if err == nil {
		err = r.spec.setState(ctx, data, req.State.Raw, &resp.State)
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading "+r.name, err.Error())
	}
}

func (r *generated) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.client.mu.Lock()
	defer r.client.mu.Unlock()
	if r.spec.Singleton {
		r.write(ctx, req.Plan, "", nil, &resp.State, &resp.Diagnostics, "Updating ")
		return
	}
	k := key(r.spec, req.State.Raw)
	found, err := r.client.lookupOne(ctx, r.spec, k)
	if err != nil {
		resp.Diagnostics.AddError("Updating "+r.name, err.Error())
		return
	}
	m := fmt.Sprint(toJSON(attributes(req.State.Raw)["marker"]))
	r.write(ctx, req.Plan, m, found["id"], &resp.State, &resp.Diagnostics, "Updating ")
}

// Delete forgets a Singleton, which has nothing to delete.
func (r *generated) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.spec.Singleton {
		return
	}
	r.client.mu.Lock()
	defer r.client.mu.Unlock()
	k := key(r.spec, req.State.Raw)
	found, err := r.client.lookup(ctx, r.spec, k)
	switch {
	case err != nil:
	case len(found) == 0:
		// Nothing holds the Key, so an earlier delete went through
	case len(found) > 1:
		err = r.spec.ambiguous(found, k)
	default:
		query := r.spec.ids(found[0], k)
		query.Set("apply", "true")
		query.Set("async", fmt.Sprint(r.spec.Async))
		_, err = r.client.do(ctx, http.MethodDelete, r.spec.Path, query, nil)
	}
	if err != nil {
		resp.Diagnostics.AddError("Deleting "+r.name, err.Error())
	}
}

// ModifyPlan keeps the Key across an update, and replaces the object when a
// field pfSense refuses to change in place has changed.
func (r *generated) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	old, planned := attributes(req.State.Raw), attributes(req.Plan.Raw)
	for _, name := range r.spec.Key {
		if !planned[name].IsKnown() {
			planned[name] = old[name]
		}
	}
	resp.Plan.Raw = tftypes.NewValue(req.Plan.Raw.Type(), planned)
	for _, name := range slices.Concat(r.spec.Key, r.spec.CreateOnly) {
		if planned[name].IsKnown() && !planned[name].Equal(old[name]) {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root(name))
		}
	}
}

// ImportState takes the Key, its fields joined by `/`; the Read that follows
// fills in the rest. A Singleton takes any id.
func (r *generated) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	objType := resp.State.Schema.Type().TerraformType(ctx).(tftypes.Object)
	attrs := map[string]tftypes.Value{}
	for name, t := range objType.AttributeTypes {
		attrs[name] = tftypes.NewValue(t, nil)
	}
	parts := strings.SplitN(req.ID, "/", len(r.spec.Key))
	if len(parts) != len(r.spec.Key) && !r.spec.Singleton {
		resp.Diagnostics.AddError("Importing "+r.name, "the id is "+strings.Join(r.spec.Key, "/"))
		return
	}
	for i, name := range r.spec.Key {
		if t := objType.AttributeTypes[name]; t.Is(tftypes.Number) {
			if _, _, err := big.ParseFloat(parts[i], 10, 512, big.ToNearestEven); err != nil {
				resp.Diagnostics.AddError("Importing "+r.name, name+" is a number, got "+parts[i])
				return
			}
			attrs[name] = fromJSON(t, json.Number(parts[i]))
		} else {
			attrs[name] = tftypes.NewValue(t, parts[i])
		}
	}
	resp.State.Raw = tftypes.NewValue(objType, attrs)
}
