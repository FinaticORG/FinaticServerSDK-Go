// Hand-written (not generated).

package finatic

import "github.com/FinaticORG/FinaticServerSDK-Go/openapi"

// unmarshalExact is json.Unmarshal that keeps every JSON number's digits (see openapi/json_exact.go).
var unmarshalExact = openapi.UnmarshalExact
