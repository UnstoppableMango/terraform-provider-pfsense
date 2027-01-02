package integration_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	rule  = "pfsense_firewall_rule.test"
	other = "pfsense_firewall_rule.other"
)

// rulesHCL declares two rules, so the second create has to wait for a tracker
// of its own, and destroying one shifts the API id of the other.
func rulesHCL(descr string) string {
	return providerHCL() + fmt.Sprintf(`
resource "pfsense_firewall_rule" "test" {
  type        = "pass"
  interface   = ["lan"]
  ipprotocol  = "inet"
  source      = "any"
  destination = "any"
  descr       = %q
}

resource "pfsense_firewall_rule" "other" {
  type        = "block"
  interface   = ["wan"]
  ipprotocol  = "inet"
  source      = "any"
  destination = "any"
}
`, descr)
}

func called(method string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if call := method + " /api/v2/firewall/rule"; !slices.Contains(srv.Calls(), call) {
			return fmt.Errorf("the mock got no %s", call)
		}
		return nil
	}
}

func tracker(name string) func(*terraform.State) (string, error) {
	return func(s *terraform.State) (string, error) {
		return s.RootModule().Resources[name].Primary.Attributes["tracker"], nil
	}
}

func TestAccFirewallRule(t *testing.T) {
	var created string
	resource.Test(t, resource.TestCase{
		CheckDestroy: func(s *terraform.State) error {
			if n := srv.Count("/api/v2/firewall/rule"); n != 0 {
				return fmt.Errorf("the mock still holds %d rules", n)
			}
			return called("DELETE")(s)
		},
		Steps: []resource.TestStep{
			{
				Config: rulesHCL("first"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rule, "descr", "first"),
					resource.TestCheckResourceAttr(rule, "interface.0", "lan"),
					resource.TestCheckResourceAttr(rule, "statetype", "keep state"),
					resource.TestCheckResourceAttrSet(rule, "tracker"),
					resource.TestCheckNoResourceAttr(rule, "id"),
					func(s *terraform.State) error {
						created, _ = tracker(rule)(s)
						if second, _ := tracker(other)(s); second == created {
							return fmt.Errorf("both rules have tracker %s", created)
						}
						return nil
					},
					called("POST"),
				),
			},
			{
				Config: rulesHCL("second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(rule, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(other, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rule, "descr", "second"),
					resource.TestCheckResourceAttrWith(rule, "tracker", func(v string) error {
						if v != created {
							return fmt.Errorf("tracker went from %s to %s", created, v)
						}
						return nil
					}),
					called("GET"),
					called("PATCH"),
				),
			},
			{
				// A second address takes over the first rule by its Key
				Config: rulesHCL("second") + `
import {
  to = pfsense_firewall_rule.imported
  id = pfsense_firewall_rule.test.tracker
}

resource "pfsense_firewall_rule" "imported" {
  type        = "pass"
  interface   = ["lan"]
  ipprotocol  = "inet"
  source      = "any"
  destination = "any"
  descr       = "second"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("pfsense_firewall_rule.imported", "tracker", rule, "tracker"),
					resource.TestCheckResourceAttr("pfsense_firewall_rule.imported", "statetype", "keep state"),
				),
			},
		},
	})
}
