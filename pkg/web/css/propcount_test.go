package css

import "testing"

// The cascade keeps which properties are set in 256 bits.
func TestPropCountFitsMask(t *testing.T) {
	if propCount > 255 {
		t.Errorf("%d properties, and the mask in computeStyle has 256 bits", propCount)
	}
}
