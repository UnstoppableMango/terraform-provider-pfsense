package resources

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pb33f/libopenapi"
	"github.com/pb33f/libopenapi/datamodel/high/base"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
)

// Spec is what the request code needs to know about a resource, and is copied
// into client.Spec in the generated provider.
type Spec struct {
	// Path is the Singular endpoint and Plural the endpoint a Lookup queries.
	Path, Plural string
	// Key lists the attributes stored as the Terraform resource id (ADR 0001),
	// `parent_id` first for a child resource, and `marker` when Marker is set.
	Key []string
	// Marker is the field a Marker is appended to.
	Marker string
	// Singleton resources PATCH on create and forget on destroy (ADR 0002).
	Singleton bool
	// Async writes leave pfSense to apply them after it answers (ADR 0003).
	Async bool
	// CreateOnly lists the writable fields pfSense refuses to change (ADR 0004).
	CreateOnly []string
	// Sensitive lists the writeOnly fields, which pfSense never returns.
	Sensitive []string
	// CreateInterval is the least time between two creates.
	CreateInterval time.Duration
}

// Resource is one resource derived from the spec by the rule in ADR 0002.
type Resource struct {
	Name, Model string
	// Children lists the fields embedding a model that is its own resource,
	// which are left out of this one's schema (ADR 0004).
	Children []string
	Spec
}

// details reads the block every operation's description carries.
var details = regexp.MustCompile(`\*\*Endpoint type\*\*: (\w+)<br>\*\*Associated model\*\*: (\w+)<br>\*\*Parent model\*\*: (\w+)`)

type model struct {
	singular, plural, parent string
	methods                  []string
	body                     *base.Schema
}

// Derive maps every model of the spec to a resource, or to nothing, by the
// rule in ADR 0002 and the Keys in declared. It also returns the models that
// pass the rule but have no Key.
func Derive(doc *v3.Document, declared map[string]Declaration) (out []Resource, unkeyed []string, err error) {
	models := map[string]*model{}
	for path, item := range doc.Paths.PathItems.FromOldest() {
		for method, op := range item.GetOperations().FromOldest() {
			d := details.FindStringSubmatch(op.Description)
			if d == nil {
				return nil, nil, fmt.Errorf("%s %s: no Details block in the description", strings.ToUpper(method), path)
			}
			m := models[d[2]]
			if m == nil {
				m = &model{}
				models[d[2]] = m
			}
			m.parent = d[3]
			if d[1] == "Plural" {
				m.plural = path
				continue
			}
			if m.singular != "" && m.singular != path {
				return nil, nil, fmt.Errorf("model %s has two Singular endpoints, %s and %s", d[2], m.singular, path)
			}
			m.singular = path
			m.methods = append(m.methods, method)
			if method == "post" || (method == "patch" && m.body == nil) {
				m.body = requestBody(op)
			}
		}
	}

	for name, m := range models {
		if r, ok := derive(name, m, declared[name]); ok && r.Key == nil && !r.Singleton {
			unkeyed = append(unkeyed, name)
		} else if ok {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	slices.Sort(unkeyed)

	for _, child := range out {
		for i, parent := range out {
			if parent.Model == models[child.Model].parent {
				out[i].Children = append(out[i].Children, embedding(doc, parent.Model, child.Model)...)
			}
		}
	}
	return out, unkeyed, nil
}

func derive(name string, m *model, d Declaration) (Resource, bool) {
	slices.Sort(m.methods)
	r := Resource{Name: strings.ReplaceAll(strings.TrimPrefix(m.singular, "/api/v2/"), "/", "_"), Model: name}
	r.Path, r.Async, r.CreateOnly, r.CreateInterval = m.singular, d.Async, d.CreateOnly, d.CreateInterval
	fields := properties(m.body)
	for field, s := range fields {
		if s.WriteOnly != nil && *s.WriteOnly {
			r.Sensitive = append(r.Sensitive, field)
		}
	}
	slices.Sort(r.Sensitive)

	switch {
	case d.Excluded || m.singular == "":
		return r, false
	case slices.Equal(m.methods, []string{"get", "patch"}):
		r.Singleton = true
		return r, true
	case !slices.Equal(m.methods, []string{"delete", "get", "patch", "post"}) || m.plural == "":
		return r, false
	}

	r.Plural, r.Key = m.plural, d.Key
	if r.Key == nil {
		for _, field := range []string{"descr", "description"} {
			if _, ok := fields[field]; ok {
				r.Marker, r.Key = field, []string{"marker"}
				break
			}
		}
	}
	if _, ok := fields["parent_id"]; ok && r.Key != nil {
		r.Key = append([]string{"parent_id"}, r.Key...)
	}
	return r, true
}

func requestBody(op *v3.Operation) *base.Schema {
	if op.RequestBody == nil {
		return nil
	}
	if media := op.RequestBody.Content.GetOrZero("application/json"); media != nil && media.Schema != nil {
		return media.Schema.Schema()
	}
	return nil
}

func properties(s *base.Schema) map[string]*base.Schema {
	out := map[string]*base.Schema{}
	if s != nil && s.Properties != nil {
		for name, p := range s.Properties.FromOldest() {
			out[name] = p.Schema()
		}
	}
	return out
}

// embedding returns the fields of the parent's component schema that hold the
// child model, directly or as the items of a list.
func embedding(doc *v3.Document, parent, child string) []string {
	ref := "#/components/schemas/" + child
	refers := func(p *base.SchemaProxy) bool {
		if p == nil {
			return false
		}
		if p.GetReference() == ref {
			return true
		}
		return slices.ContainsFunc(p.Schema().AllOf, func(a *base.SchemaProxy) bool { return a.GetReference() == ref })
	}
	var out []string
	if p := doc.Components.Schemas.GetOrZero(parent); p != nil && p.Schema().Properties != nil {
		for name, s := range p.Schema().Properties.FromOldest() {
			if items := s.Schema().Items; refers(s) || (items != nil && refers(items.A)) {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return out
}

func Read(path string) ([]Resource, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	doc, err := libopenapi.NewDocument(data)
	if err != nil {
		return nil, nil, err
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		return nil, nil, err
	}
	return Derive(&model.Model, Declared)
}
