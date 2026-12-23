package css

import "testing"

// The cascade keeps which properties are set in 128 bits.
func TestPropCountFitsMask(t *testing.T) {
	if propCount > 128 {
		t.Errorf("%d properties, and the mask in computeStyle has 128 bits", propCount)
	}
}
