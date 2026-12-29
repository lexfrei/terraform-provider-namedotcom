package namedotcom

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/namedotcom/go/v4/namecom"
)

// Ensure the data source satisfies the required framework interfaces.
var (
	_ datasource.DataSource              = (*domainsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*domainsDataSource)(nil)
)

// domainsDataSource lists the domains in the account.
type domainsDataSource struct {
	client *namecom.NameCom
}

// domainsModel maps the domains data source schema to a Go struct.
type domainsModel struct {
	Domains     []domainModel  `tfsdk:"domains"`
	DomainNames []types.String `tfsdk:"domain_names"`
}

// domainModel holds the domain attributes that both data sources export. It
// leaves out the contacts that the API returns, because they are personal data.
type domainModel struct {
	DomainName       types.String `tfsdk:"domain_name"`
	Locked           types.Bool   `tfsdk:"locked"`
	AutorenewEnabled types.Bool   `tfsdk:"autorenew_enabled"`
	PrivacyEnabled   types.Bool   `tfsdk:"privacy_enabled"`
	CreateDate       types.String `tfsdk:"create_date"`
	ExpireDate       types.String `tfsdk:"expire_date"`
}

// NewDomainsDataSource is the data source factory registered with the provider.
//
//nolint:ireturn // The framework contract requires returning the datasource.DataSource interface.
func NewDomainsDataSource() datasource.DataSource {
	return &domainsDataSource{}
}

func (d *domainsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domains"
}

func (d *domainsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists every domain in the Name.com account that the provider credentials belong to.",
		Attributes: map[string]schema.Attribute{
			keyDomains: schema.ListNestedAttribute{
				Computed:    true,
				Description: "Domains is the list of domains in the account.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: domainAttributes(schema.StringAttribute{
						Computed:    true,
						Description: descDomainName,
					}),
				},
			},
			keyDomainNames: schema.SetAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "DomainNames is the set of domain names in the account, for use with contains().",
			},
		},
	}
}

func (d *domainsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	client, ok := configureClient(req.ProviderData, &resp.Diagnostics)
	if !ok {
		return
	}

	d.client = client
}

func (d *domainsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	domains, err := listDomainsAPI(ctx, d.client)
	if err != nil {
		resp.Diagnostics.AddError("Error listing domains", err.Error())

		return
	}

	model := newDomainsModel(domains)

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// domainAttributes returns the schema of domainModel. The caller supplies the
// domain_name attribute, which is an input in one data source and an output in
// the other.
func domainAttributes(domainName schema.StringAttribute) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		keyDomainName: domainName,
		keyLocked: schema.BoolAttribute{
			Computed:    true,
			Description: "Locked indicates that the domain cannot be transferred to another registrar.",
		},
		keyAutorenewEnabled: schema.BoolAttribute{
			Computed:    true,
			Description: "AutorenewEnabled indicates if the domain will attempt to renew automatically before expiration.",
		},
		keyPrivacyEnabled: schema.BoolAttribute{
			Computed:    true,
			Description: "PrivacyEnabled reflects if Whois Privacy is enabled for this domain.",
		},
		keyCreateDate: schema.StringAttribute{
			Computed:    true,
			Description: "CreateDate is the date the domain was created at the registry.",
		},
		keyExpireDate: schema.StringAttribute{
			Computed:    true,
			Description: "ExpireDate is the date the domain will expire.",
		},
	}
}

// newDomainsModel translates the API's domain list. Both collections are empty
// rather than null for an account without domains, so contains() still works.
func newDomainsModel(domains []*namecom.Domain) domainsModel {
	model := domainsModel{
		Domains:     make([]domainModel, 0, len(domains)),
		DomainNames: make([]types.String, 0, len(domains)),
	}

	for _, domain := range domains {
		model.Domains = append(model.Domains, newDomainModel(domain))
		model.DomainNames = append(model.DomainNames, types.StringValue(domain.DomainName))
	}

	return model
}

// newDomainModel translates one API domain.
func newDomainModel(domain *namecom.Domain) domainModel {
	return domainModel{
		DomainName:       types.StringValue(domain.DomainName),
		Locked:           types.BoolValue(domain.Locked),
		AutorenewEnabled: types.BoolValue(domain.AutorenewEnabled),
		PrivacyEnabled:   types.BoolValue(domain.PrivacyEnabled),
		CreateDate:       types.StringValue(domain.CreateDate),
		ExpireDate:       types.StringValue(domain.ExpireDate),
	}
}
