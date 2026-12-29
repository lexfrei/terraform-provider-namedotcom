package namedotcom

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/namedotcom/go/v4/namecom"
)

// Ensure the data source satisfies the required framework interfaces.
var (
	_ datasource.DataSource              = (*domainDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*domainDataSource)(nil)
)

// domainDataSource reads one domain in the account.
type domainDataSource struct {
	client *namecom.NameCom
}

// domainDetailsModel maps the domain data source schema to a Go struct.
type domainDetailsModel struct {
	domainModel

	Nameservers []types.String `tfsdk:"nameservers"`
}

// NewDomainDataSource is the data source factory registered with the provider.
//
//nolint:ireturn // The framework contract requires returning the datasource.DataSource interface.
func NewDomainDataSource() datasource.DataSource {
	return &domainDataSource{}
}

func (d *domainDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain"
}

func (d *domainDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := domainAttributes(schema.StringAttribute{
		Required:    true,
		Description: descDomainName,
	})
	attributes[keyNameservers] = schema.SetAttribute{
		Computed:    true,
		ElementType: types.StringType,
		Description: "Nameservers is the set of nameservers for this domain.",
	}

	resp.Schema = schema.Schema{
		Description: "Reads one domain in the Name.com account that the provider credentials belong to. " +
			"Fails when the domain is not in the account.",
		Attributes: attributes,
	}
}

func (d *domainDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	client, ok := configureClient(req.ProviderData, &resp.Diagnostics)
	if !ok {
		return
	}

	d.client = client
}

func (d *domainDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var domainName types.String

	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(keyDomainName), &domainName)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// An empty name would request the domain list instead of one domain.
	if domainName.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root(keyDomainName), "Invalid domain name", "The domain_name must not be empty.")

		return
	}

	domain, found, err := getDomainAPI(ctx, d.client, domainName.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading domain", err.Error())

		return
	}

	if !found {
		resp.Diagnostics.AddAttributeError(
			path.Root(keyDomainName),
			"Domain not found in this Name.com account",
			fmt.Sprintf("The domain %q is not in the Name.com account that the provider credentials belong to.", domainName.ValueString()),
		)

		return
	}

	model := newDomainDetailsModel(domain)
	// Keep the configured spelling, so the input never changes on read.
	model.DomainName = domainName

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// newDomainDetailsModel translates one API domain, including its nameservers.
func newDomainDetailsModel(domain *namecom.Domain) domainDetailsModel {
	model := domainDetailsModel{
		domainModel: newDomainModel(domain),
		Nameservers: make([]types.String, 0, len(domain.Nameservers)),
	}

	for _, nameserver := range domain.Nameservers {
		model.Nameservers = append(model.Nameservers, types.StringValue(nameserver))
	}

	return model
}
