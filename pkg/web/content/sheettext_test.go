package content

import "testing"

func TestSheetTextHasNoByteOrderMark(t *testing.T) {
	if got := sheetText([]byte("\xef\xbb\xbf:root{--a:1px}")); got != ":root{--a:1px}" {
		t.Errorf("%q", got)
	}
}
