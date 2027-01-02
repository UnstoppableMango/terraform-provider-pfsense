// Package resources derives the provider's resources from the spec, and
// declares what the spec can't say about a model: its Key, its create-only
// fields and whether its writes stay asynchronous.
package resources

import "time"

// Declaration is what the REST API source at the pinned tag says about a
// model and the spec doesn't.
type Declaration struct {
	// Key is a `unique` field, the `unique_together_fields`, a field pfSense
	// assigns once, or `id` when the API id is a stable string (ADR 0001).
	// A model without one is keyed by a Marker, when it has a field for it.
	Key []string
	// CreateOnly lists the writable fields marked `editable: false` (ADR 0004).
	CreateOnly []string
	// CreateInterval is the least time between two creates.
	CreateInterval time.Duration
	// Async keeps `async: true`, as applying the write breaks the request (ADR 0003).
	Async bool
	// Excluded models pass the rule but must never be generated.
	Excluded bool
}

func key(fields ...string) Declaration { return Declaration{Key: fields} }

// Declared holds every model whose Declaration isn't empty.
var Declared = map[string]Declaration{
	"CertificateRevocationList": {CreateOnly: []string{"caref", "method", "text"}},
	"AuthServer":                key("name"),
	"BINDAccessList":            key("name"),
	"BINDZone":                  key("name"),
	"DHCPServer":                key("id"),
	"DHCPServerCustomOption":    key("number"),
	"DHCPServerStaticMapping":   key("mac"),
	"FirewallAlias":             key("name"),
	"FirewallRule": {
		Key:        []string{"tracker"},
		CreateOnly: []string{"floating"},
		// pfSense stamps tracker with the current second and doesn't check
		// that it is unique.
		CreateInterval: time.Second,
	},
	"FreeRADIUSClient":            key("addr"),
	"FreeRADIUSInterface":         key("addr", "port", "ip_version"),
	"FreeRADIUSMAC":               key("mac"),
	"FreeRADIUSUser":              key("username"),
	"HAProxyBackend":              key("name"),
	"HAProxyBackendErrorFile":     key("errorcode"),
	"HAProxyBackendServer":        key("name"),
	"HAProxyDNSResolver":          key("name"),
	"HAProxyEmailMailer":          key("name"),
	"HAProxyFile":                 key("name"),
	"HAProxyFrontendErrorFile":    key("errorcode"),
	"InterfaceGroup":              {CreateOnly: []string{"ifname"}},
	"InterfaceVLAN":               {CreateOnly: []string{"if"}},
	"NetworkInterface":            key("id"),
	"OpenVPNClient":               key("vpnid"),
	"OpenVPNServer":               key("vpnid"),
	"RESTAPIVersion":              {Excluded: true}, // a PATCH upgrades the package
	"RoutingGatewayGroupPriority": key("gateway"),
	"ServiceWatchdog":             key("name"),
	"TrafficShaper":               key("interface"),
	"TrafficShaperLimiter":        key("name"),
	"TrafficShaperLimiterQueue":   key("name"),
	"TrafficShaperQueue":          key("name"),
	"UserGroup":                   key("name"),
	"WebGUISettings":              {Async: true}, // its apply restarts nginx
}
