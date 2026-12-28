// Package resources declares what the spec can't say about each generated
// resource: its endpoints, its Key and its create-only fields.
package resources

import "time"

type Resource struct {
	// Path is the Singular endpoint and Plural the endpoint a Lookup queries.
	Path, Plural string
	// Key is the attribute stored as the Terraform resource id (ADR 0001).
	Key string
	// CreateOnly lists the writable fields the REST API source marks
	// `editable: false` (ADR 0004).
	CreateOnly []string
	// CreateInterval is the least time between two creates.
	CreateInterval time.Duration
}

var All = map[string]Resource{
	"firewall_rule": {
		Path:       "/api/v2/firewall/rule",
		Plural:     "/api/v2/firewall/rules",
		Key:        "tracker",
		CreateOnly: []string{"floating"},
		// pfSense stamps tracker with the current second and doesn't check
		// that it is unique.
		CreateInterval: time.Second,
	},
}
