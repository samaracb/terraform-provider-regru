package provider

import (
	"terraform-provider-regru/client"
	"terraform-provider-regru/resource/resources"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Provider returns a terraform.ResourceProvider.
func Provider() *schema.Provider {
	return &schema.Provider{
		Schema: map[string]*schema.Schema{
			"username": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "Reg.ru username",
			},
			"password": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "Reg.ru password",
				Sensitive:   true,
			},
		},
		ResourcesMap: map[string]*schema.Resource{
			"regru_dns_a_record":     resources.ResourceDNSARecord(),
			"regru_dns_aaaa_record":  resources.ResourceDNSAAAARecord(),
			"regru_dns_cname_record": resources.ResourceDNSCNAMERecord(),
			"regru_dns_mx_record":    resources.ResourceDNSMXRecord(),
			"regru_dns_ns_record":    resources.ResourceDNSNSRecord(),
			"regru_dns_txt_record":   resources.ResourceDNSTXTRecord(),
			"regru_dns_srv_record":   resources.ResourceDNSSRVRecord(),
			"regru_dns_caa_record":   resources.ResourceDNSCAARecord(),
		},
		ConfigureFunc: providerConfigure,
	}
}

// providerConfigure configures the provider with a cached client
func providerConfigure(d *schema.ResourceData) (interface{}, error) {
	username := d.Get("username").(string)
	password := d.Get("password").(string)

	return client.NewClient(username, password), nil
}
