package css

import "testing"

// The cascade keeps which properties are set in 320 bits.
func TestPropCountFitsMask(t *testing.T) {
	if propCount > 319 {
		t.Errorf("%d properties, and the mask in computeStyle has 320 bits", propCount)
	}
}
