package integration_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// crud is a resource the acceptance test creates, updates by changing descr,
// imports by its Key and destroys.
type crud struct {
	name, path, config, importID string
	key                          []string
}

func (c crud) hcl(label, descr string) string {
	return fmt.Sprintf("resource %q %q {\n%s\n  descr = %q\n}\n", "pfsense_"+c.name, label, c.config, descr)
}

func (c crud) address(label string) string { return "pfsense_" + c.name + "." + label }

func TestAccGeneratedResources(t *testing.T) {
	for _, c := range []crud{
		{
			name: "firewall_alias", path: "/api/v2/firewall/alias",
			config:   `  name = "web"` + "\n" + `  type = "host"` + "\n" + `  address = ["10.0.0.1"]`,
			key:      []string{"name"},
			importID: `"web"`,
		},
		{
			name: "firewall_nat_port_forward", path: "/api/v2/firewall/nat/port_forward",
			config: strings.Join([]string{
				`  interface = "wan"`, `  protocol = "tcp"`, `  source = "any"`, `  destination = "wan:ip"`,
				`  destination_port = "443"`, `  target = "10.0.0.2"`, `  local_port = "443"`,
			}, "\n"),
			key:      []string{"marker"},
			importID: "pfsense_firewall_nat_port_forward.test.marker",
		},
		{
			name: "services_dhcp_server_static_mapping", path: "/api/v2/services/dhcp_server/static_mapping",
			config:   `  parent_id = "lan"` + "\n" + `  mac = "00:11:22:33:44:55"` + "\n" + `  ipaddr = "10.0.0.10"`,
			key:      []string{"parent_id", "mac"},
			importID: `"lan/00:11:22:33:44:55"`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			var key map[string]string
			test, imported := c.address("test"), c.address("imported")
			resource.Test(t, resource.TestCase{
				CheckDestroy: func(*terraform.State) error {
					if n := srv.Count(c.path); n != 0 {
						return fmt.Errorf("the mock still holds %d objects at %s", n, c.path)
					}
					return nil
				},
				Steps: []resource.TestStep{
					{
						Config: providerHCL() + c.hcl("test", "first"),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(test, "descr", "first"),
							resource.TestCheckNoResourceAttr(test, "id"),
							func(s *terraform.State) error {
								key = map[string]string{}
								for _, name := range c.key {
									if key[name] = s.RootModule().Resources[test].Primary.Attributes[name]; key[name] == "" {
										return fmt.Errorf("%s has no %s", test, name)
									}
								}
								return nil
							},
						),
					},
					{
						Config: providerHCL() + c.hcl("test", "second"),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(test, plancheck.ResourceActionUpdate)},
						},
						Check: func(s *terraform.State) error {
							attrs := s.RootModule().Resources[test].Primary.Attributes
							if attrs["descr"] != "second" {
								return fmt.Errorf("descr is %q", attrs["descr"])
							}
							for name, v := range key {
								if attrs[name] != v {
									return fmt.Errorf("%s went from %s to %s", name, v, attrs[name])
								}
							}
							if !slices.Contains(srv.Calls(), "PATCH "+c.path) {
								return fmt.Errorf("the mock got no PATCH %s", c.path)
							}
							return nil
						},
					},
					{
						// A second address takes over the object by its Key
						Config: providerHCL() + c.hcl("test", "second") + c.hcl("imported", "second") +
							fmt.Sprintf("import {\n  to = %s\n  id = %s\n}\n", imported, c.importID),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttrPair(imported, c.key[len(c.key)-1], test, c.key[len(c.key)-1]),
							resource.TestCheckResourceAttr(imported, "descr", "second"),
						),
					},
				},
			})
		})
	}
}

func TestAccSingleton(t *testing.T) {
	const hostname = "pfsense_system_hostname.test"
	config := func(name string) string {
		return providerHCL() + fmt.Sprintf(`
resource "pfsense_system_hostname" "test" {
  hostname = %q
  domain   = "home.arpa"
}
`, name)
	}
	var applied int
	resource.Test(t, resource.TestCase{
		CheckDestroy: func(*terraform.State) error {
			for _, call := range srv.Calls()[applied:] {
				if strings.HasSuffix(call, "/api/v2/system/hostname") && !strings.HasPrefix(call, "GET ") {
					return fmt.Errorf("destroy sent %s, expected it to leave the hostname alone", call)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config("fw"),
				Check:  resource.TestCheckResourceAttr(hostname, "hostname", "fw"),
			},
			{
				Config: config("gw"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(hostname, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(hostname, "hostname", "gw"),
					func(*terraform.State) error {
						applied = len(srv.Calls())
						return nil
					},
				),
			},
		},
	})
}
