package finatic

import (
	"reflect"
	"testing"

	"github.com/FinaticORG/FinaticServerSDK-Go/openapi"
)

// The generated client moved to the openapi sub-package; the root package re-exports it so existing
// imports (finatic.FDXBrokerPosition, finatic.NewConfiguration, ...) keep compiling and mean the same thing.
func TestRootReExportsTheGeneratedSurface(t *testing.T) {
	if reflect.TypeOf(FDXBrokerPosition{}) != reflect.TypeOf(openapi.FDXBrokerPosition{}) {
		t.Fatal("finatic.FDXBrokerPosition is not the openapi type")
	}
	var _ *APIClient = openapi.NewAPIClient(openapi.NewConfiguration())
	var _ *Configuration = NewConfiguration()
	var status FDXOrderStatus = FDXOrderStatus("FILLED")
	if !status.IsValid() {
		t.Fatal("enum alias lost its methods")
	}
	if d, err := NewDecimal("1.50"); err != nil || d != openapi.Decimal("1.50") {
		t.Fatalf("Decimal alias: %v %v", d, err)
	}
}
