package namedotcom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/cockroachdb/errors"
	"github.com/namedotcom/go/v4/namecom"
)

const domainsEndpoint = "/v4/domains"

// errPageNotAdvancing reports a next page that is not after the current one.
var errPageNotAdvancing = errors.New("API returned a next page that does not advance")

// apiError is a non-200 answer from the Name.com API. Unlike the SDK's error it
// keeps the HTTP status, so callers can tell a missing domain from a request
// that was rejected for another reason.
type apiError struct {
	StatusCode int
	Message    string
}

func (e *apiError) Error() string {
	text := fmt.Sprintf("API returned status %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	if e.Message != "" {
		text += ": " + e.Message
	}

	return text
}

// listDomainsAPI fetches every domain in the account, following NextPage until
// the API reports no further page.
func listDomainsAPI(ctx context.Context, client *namecom.NameCom) ([]*namecom.Domain, error) {
	var domains []*namecom.Domain

	page := int32(1)

	for {
		var response namecom.ListDomainsResponse

		query := url.Values{"page": {strconv.Itoa(int(page))}}

		err := getAPI(ctx, client, domainsEndpoint, query, &response)
		if err != nil {
			return nil, errors.Wrapf(err, "listing domains, page %d", page)
		}

		domains = append(domains, response.Domains...)

		if response.NextPage == 0 {
			return domains, nil
		}

		// Never loop forever on a page number that does not advance.
		if response.NextPage <= page {
			return nil, errors.Wrapf(errPageNotAdvancing, "listing domains, page %d, next page %d", page, response.NextPage)
		}

		page = response.NextPage
	}
}

// getDomainAPI fetches one domain. The boolean result is false only when the
// API answers 404; any other failure is returned as an error.
func getDomainAPI(ctx context.Context, client *namecom.NameCom, domainName string) (*namecom.Domain, bool, error) {
	var domain namecom.Domain

	err := getAPI(ctx, client, domainsEndpoint+"/"+url.PathEscape(domainName), nil, &domain)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil, false, nil
		}

		return nil, false, errors.Wrapf(err, "reading domain %q", domainName)
	}

	return &domain, true, nil
}

// getAPI sends a rate-limited GET request with the SDK client's settings and
// decodes the JSON answer into out. It does not use the SDK's ListDomains and
// GetDomain because SDK v4.0.2 drops query parameters, so ListDomains always
// returns the first page, and because its errors omit the HTTP status.
func getAPI(ctx context.Context, client *namecom.NameCom, endpoint string, query url.Values, out any) error {
	err := RespectRateLimits(ctx)
	if err != nil {
		return errors.Wrap(err, "rate limiting error")
	}

	target := client.Server + endpoint
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return errors.Wrap(err, "building API request")
	}

	request.SetBasicAuth(client.User, client.Token)

	response, err := client.Client.Do(request)
	if err != nil {
		return errors.Wrap(err, "sending API request")
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return newAPIError(response)
	}

	err = json.NewDecoder(response.Body).Decode(out)
	if err != nil {
		return errors.Wrap(err, "decoding API response")
	}

	return nil
}

// newAPIError builds an apiError from a non-200 response. The message stays
// empty when the body is not the JSON error the API documents.
func newAPIError(response *http.Response) *apiError {
	apiErr := &apiError{StatusCode: response.StatusCode}

	var body namecom.ErrorResponse

	err := json.NewDecoder(response.Body).Decode(&body)
	if err != nil {
		return apiErr
	}

	apiErr.Message = body.Message
	if body.Details != "" {
		apiErr.Message += ": " + body.Details
	}

	return apiErr
}
