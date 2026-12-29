//nolint:paralleltest // most of these tests exercise the global rate limiter
package namedotcom

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cockroachdb/errors"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/namedotcom/go/v4/namecom"
)

// exampleDomainBody is a full API answer, including contacts, which must never
// reach the state.
const exampleDomainBody = `{"domainName":"example.com","nameservers":["ns1.example.com","ns2.example.com"],` +
	`"contacts":{"registrant":{"firstName":"Jane","email":"jane@example.com"}},` +
	`"locked":true,"autorenewEnabled":true,"expireDate":"2030-01-02T03:04:05Z","createDate":"2020-01-02T03:04:05Z"}`

// dataSourceMock returns a client whose API answers every request with handler.
func dataSourceMock(t *testing.T, handler http.HandlerFunc) *namecom.NameCom {
	t.Helper()

	InitRateLimiters(defaultPerSecondLimit, defaultPerHourLimit)

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return namecom.Mock("u", "t", server.URL)
}

// statusMock returns a client whose API answers every request with one status
// and body.
func statusMock(t *testing.T, status int, body string) *namecom.NameCom {
	t.Helper()

	return dataSourceMock(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		fmt.Fprint(writer, body)
	})
}

func dataSourceSchema(t *testing.T, source datasource.DataSource) dschema.Schema {
	t.Helper()

	var resp datasource.SchemaResponse

	source.Schema(context.Background(), datasource.SchemaRequest{}, &resp)

	diags := resp.Schema.ValidateImplementation(context.Background())
	if diags.HasError() {
		t.Fatalf("invalid schema: %v", diags)
	}

	return resp.Schema
}

// readDomain runs the namedotcom_domain Read method for one domain name. It
// reuses tfsdk.State.Set (Config has no Set) to build the raw config value.
func readDomain(t *testing.T, client *namecom.NameCom, domainName string) datasource.ReadResponse {
	t.Helper()

	source := &domainDataSource{client: client}
	config := tfsdk.State{Schema: dataSourceSchema(t, source)}

	diags := config.Set(context.Background(), &domainDetailsModel{DomainName: types.StringValue(domainName)})
	if diags.HasError() {
		t.Fatalf("building config: %v", diags)
	}

	req := datasource.ReadRequest{Config: tfsdk.Config(config)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: config.Schema}}

	source.Read(context.Background(), req, &resp)

	return resp
}

// onlyError returns the single error in diags as one string.
func onlyError(t *testing.T, diags diag.Diagnostics) string {
	t.Helper()

	if diags.ErrorsCount() != 1 {
		t.Fatalf("got %d errors, want 1: %v", diags.ErrorsCount(), diags)
	}

	return diags.Errors()[0].Summary() + ": " + diags.Errors()[0].Detail()
}

func TestListDomainsAPI_FollowsNextPage(t *testing.T) {
	answers := map[string]string{
		"1": `{"domains":[{"domainName":"one.example"},{"domainName":"two.example"}],"nextPage":2,"lastPage":3}`,
		"2": `{"domains":[{"domainName":"three.example"}],"nextPage":3,"lastPage":3}`,
		"3": `{"domains":[{"domainName":"four.example"}]}`,
	}

	var pages []string

	client := dataSourceMock(t, func(writer http.ResponseWriter, request *http.Request) {
		page := request.URL.Query().Get("page")
		pages = append(pages, page)

		fmt.Fprint(writer, answers[page])
	})

	domains, err := listDomainsAPI(context.Background(), client)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	names := make([]string, 0, len(domains))
	for _, domain := range domains {
		names = append(names, domain.DomainName)
	}

	if want := []string{"one.example", "two.example", "three.example", "four.example"}; !slices.Equal(names, want) {
		t.Errorf("domains = %v, want %v", names, want)
	}

	if want := []string{"1", "2", "3"}; !slices.Equal(pages, want) {
		t.Errorf("requested pages = %v, want %v", pages, want)
	}
}

func TestGetDomainAPI_SendsAuthenticatedGet(t *testing.T) {
	client := dataSourceMock(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/v4/domains/example.com" {
			t.Errorf("unexpected request: %s %s", request.Method, request.URL)
		}

		user, token, _ := request.BasicAuth()
		if user != "u" || token != "t" {
			t.Errorf("unexpected credentials: %q, %q", user, token)
		}

		fmt.Fprint(writer, exampleDomainBody)
	})

	_, found, err := getDomainAPI(context.Background(), client, "example.com")
	if err != nil || !found {
		t.Fatalf("found = %v, err = %v; want the domain", found, err)
	}
}

// TestListDomainsAPI_StopsWhenPageDoesNotAdvance guards against an endless loop
// when the API keeps announcing the same next page.
func TestListDomainsAPI_StopsWhenPageDoesNotAdvance(t *testing.T) {
	client := statusMock(t, http.StatusOK, `{"domains":[{"domainName":"example.com"}],"nextPage":2}`)

	_, err := listDomainsAPI(context.Background(), client)
	if !errors.Is(err, errPageNotAdvancing) {
		t.Fatalf("err = %v, want errPageNotAdvancing", err)
	}
}

// TestListDomainsAPI_ErrorOnLaterPage confirms that a failure part-way through
// never yields a partial list.
func TestListDomainsAPI_ErrorOnLaterPage(t *testing.T) {
	client := dataSourceMock(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("page") == "1" {
			fmt.Fprint(writer, `{"domains":[{"domainName":"example.com"}],"nextPage":2}`)

			return
		}

		http.Error(writer, `{"message":"server error"}`, http.StatusInternalServerError)
	})

	domains, err := listDomainsAPI(context.Background(), client)
	if err == nil {
		t.Fatal("expected an error from the second page")
	}

	if domains != nil {
		t.Errorf("expected no partial list, got %d domains", len(domains))
	}
}

func TestGetDomainAPI_HonoursContext(t *testing.T) {
	client := statusMock(t, http.StatusOK, exampleDomainBody)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err := getDomainAPI(ctx, client, "example.com")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestDomainsRead_SetsState(t *testing.T) {
	source := &domainsDataSource{client: statusMock(t, http.StatusOK, `{"domains":[`+exampleDomainBody+`,{"domainName":"example.net"}]}`)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: dataSourceSchema(t, source)}}

	source.Read(context.Background(), datasource.ReadRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
	}

	var got domainsModel

	diags := resp.State.Get(context.Background(), &got)
	if diags.HasError() {
		t.Fatalf("reading state: %v", diags)
	}

	if len(got.Domains) != 2 || len(got.DomainNames) != 2 {
		t.Fatalf("got %d domains and %d names, want 2 and 2", len(got.Domains), len(got.DomainNames))
	}

	assertExampleDomain(t, &got.Domains[0])

	if got.Domains[1].Locked.IsNull() || got.Domains[1].Locked.ValueBool() {
		t.Errorf("locked = %v, want false when the API omits it", got.Domains[1].Locked)
	}
}

// TestDomainsRead_EmptyAccount pins empty, non-null collections, so that
// contains() evaluates to false instead of failing on a null value.
func TestDomainsRead_EmptyAccount(t *testing.T) {
	source := &domainsDataSource{client: statusMock(t, http.StatusOK, `{}`)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: dataSourceSchema(t, source)}}

	source.Read(context.Background(), datasource.ReadRequest{}, &resp)

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
	}

	var got domainsModel

	diags := resp.State.Get(context.Background(), &got)
	if diags.HasError() {
		t.Fatalf("reading state: %v", diags)
	}

	if got.Domains == nil || got.DomainNames == nil {
		t.Error("expected empty collections, got null")
	}
}

func TestDomainsRead_ReportsStatus(t *testing.T) {
	source := &domainsDataSource{client: statusMock(t, http.StatusUnauthorized, `{"message":"Unauthenticated"}`)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: dataSourceSchema(t, source)}}

	source.Read(context.Background(), datasource.ReadRequest{}, &resp)

	if text := onlyError(t, resp.Diagnostics); !strings.Contains(text, "401") {
		t.Errorf("error %q does not contain the status code", text)
	}
}

func TestDomainRead_SetsState(t *testing.T) {
	resp := readDomain(t, statusMock(t, http.StatusOK, exampleDomainBody), "example.com")

	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
	}

	var got domainDetailsModel

	diags := resp.State.Get(context.Background(), &got)
	if diags.HasError() {
		t.Fatalf("reading state: %v", diags)
	}

	assertExampleDomain(t, &got.domainModel)

	if len(got.Nameservers) != 2 {
		t.Errorf("got %d nameservers, want 2", len(got.Nameservers))
	}
}

func TestDomainRead_NotFound(t *testing.T) {
	resp := readDomain(t, statusMock(t, http.StatusNotFound, `{"message":"Not Found"}`), "missing.example")
	text := onlyError(t, resp.Diagnostics)

	if !strings.Contains(text, `"missing.example" is not in the Name.com account`) {
		t.Errorf("error %q does not name the domain and the account", text)
	}
}

// TestDomainRead_OtherErrorsAreNotNotFound confirms that only the status decides
// what counts as not found, even when the message contains the words.
func TestDomainRead_OtherErrorsAreNotNotFound(t *testing.T) {
	cases := []struct {
		status int
		body   string
	}{
		{http.StatusUnauthorized, `{"message":"Unauthenticated","details":"User not found"}`},
		{http.StatusForbidden, `{"message":"Permission Denied"}`},
		{http.StatusInternalServerError, `<html>server error</html>`},
	}

	for _, testCase := range cases {
		t.Run(http.StatusText(testCase.status), func(t *testing.T) {
			resp := readDomain(t, statusMock(t, testCase.status, testCase.body), "example.com")
			text := onlyError(t, resp.Diagnostics)

			if !strings.Contains(text, fmt.Sprintf("status %d", testCase.status)) {
				t.Errorf("error %q does not contain the status code", text)
			}

			if strings.Contains(text, "is not in the Name.com account") {
				t.Errorf("error %q was reported as a missing domain", text)
			}
		})
	}
}

func TestDomainRead_RejectsEmptyName(t *testing.T) {
	client := dataSourceMock(t, func(_ http.ResponseWriter, request *http.Request) {
		t.Errorf("unexpected request: %s", request.URL)
	})

	resp := readDomain(t, client, "")
	_ = onlyError(t, resp.Diagnostics)
}

func TestDataSourceConfigure(t *testing.T) {
	t.Parallel()

	client := &namecom.NameCom{}

	for _, source := range []datasource.DataSourceWithConfigure{&domainsDataSource{}, &domainDataSource{}} {
		var resp datasource.ConfigureResponse

		source.Configure(context.Background(), datasource.ConfigureRequest{ProviderData: client}, &resp)

		if resp.Diagnostics.HasError() {
			t.Errorf("unexpected diagnostics: %v", resp.Diagnostics)
		}
	}
}

// TestDataSourceSchemas pins the exported attributes, so that personal data such
// as contacts cannot be added unnoticed.
func TestDataSourceSchemas(t *testing.T) {
	t.Parallel()

	common := []string{"autorenew_enabled", "create_date", "domain_name", "expire_date", "locked", "privacy_enabled"}

	domain := dataSourceSchema(t, &domainDataSource{})
	assertAttributes(t, domain.Attributes, append([]string{"nameservers"}, common...))

	if !domain.Attributes["domain_name"].IsRequired() {
		t.Error("domain_name should be required")
	}

	domains := dataSourceSchema(t, &domainsDataSource{})
	assertAttributes(t, domains.Attributes, []string{"domain_names", "domains"})

	nested, ok := domains.Attributes["domains"].(dschema.ListNestedAttribute)
	if !ok {
		t.Fatalf("domains should be a nested list, got %T", domains.Attributes["domains"])
	}

	assertAttributes(t, nested.NestedObject.Attributes, common)
}

func assertAttributes(t *testing.T, attrs map[string]dschema.Attribute, want []string) {
	t.Helper()

	if len(attrs) != len(want) {
		t.Errorf("got %d attributes, want %d", len(attrs), len(want))
	}

	for _, name := range want {
		if _, ok := attrs[name]; !ok {
			t.Errorf("schema is missing attribute %q", name)
		}
	}
}

// assertExampleDomain checks the translation of exampleDomainBody.
func assertExampleDomain(t *testing.T, got *domainModel) {
	t.Helper()

	if got.DomainName.ValueString() != "example.com" {
		t.Errorf("domain_name = %q, want %q", got.DomainName.ValueString(), "example.com")
	}

	if !got.Locked.ValueBool() || !got.AutorenewEnabled.ValueBool() || got.PrivacyEnabled.ValueBool() {
		t.Errorf("unexpected flags: %+v", got)
	}

	if got.CreateDate.ValueString() != "2020-01-02T03:04:05Z" || got.ExpireDate.ValueString() != "2030-01-02T03:04:05Z" {
		t.Errorf("unexpected dates: %+v", got)
	}
}
