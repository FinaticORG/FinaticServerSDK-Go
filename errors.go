// Hand-written (not generated).

package finatic

import (
	"net/http"
	"strconv"
	"strings"
)

// errorField extracts the offending field from an API error: error.field,
// else error.details.field, else the first error.fields[].path, else the first
// error.details.errors[].loc, else the first 422 detail[].loc joined with ".". It returns "" when there is none.
func errorField(errBody map[string]interface{}, detail interface{}) string {
	if v, ok := errBody["field"].(string); ok && v != "" {
		return v
	}
	if details, ok := errBody["details"].(map[string]interface{}); ok {
		if v, ok := details["field"].(string); ok && v != "" {
			return v
		}
	}
	if fields, ok := errBody["fields"].([]interface{}); ok {
		for _, f := range fields {
			if m, ok := f.(map[string]interface{}); ok {
				if v, ok := m["path"].(string); ok && v != "" {
					return v
				}
			}
		}
	}
	if details, ok := errBody["details"].(map[string]interface{}); ok {
		if v := locJoin(details["errors"]); v != "" {
			return v
		}
	}
	return locJoin(detail)
}

// locJoin joins the loc of the first item that has one with ".".
func locJoin(detail interface{}) string {
	if items, ok := detail.([]interface{}); ok {
		for _, item := range items {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if loc, ok := m["loc"].([]interface{}); ok && len(loc) > 0 {
				parts := make([]string, 0, len(loc))
				for _, p := range loc {
					switch v := p.(type) {
					case string:
						parts = append(parts, v)
					case float64:
						parts = append(parts, strconv.Itoa(int(v)))
					}
				}
				return strings.Join(parts, ".")
			}
		}
	}
	return ""
}

// AsAPIError converts an error returned by any generated call into an
// *APIError (status, code, message, field, trace id, details). Pass the
// *http.Response returned next to the error. Errors that are not a Finatic
// API failure come back unchanged.
//
//	_, httpResp, err := client.API.AccountsAPI.ListAccounts(client.Context(ctx)).Execute()
//	if err != nil {
//		var apiErr *finatic.APIError
//		if errors.As(finatic.AsAPIError(err, httpResp), &apiErr) { ... }
//	}
func AsAPIError(err error, httpResp *http.Response) error {
	if err == nil {
		return nil
	}
	return asAPIError(err, httpResp)
}
