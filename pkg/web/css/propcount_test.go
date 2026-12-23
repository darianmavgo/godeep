package css

import "testing"

// The cascade keeps which properties are set in 192 bits.
func TestPropCountFitsMask(t *testing.T) {
	if propCount > 192 {
		t.Errorf("%d properties, and the mask in computeStyle has 192 bits", propCount)
	}
}
