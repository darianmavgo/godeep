package css

import "testing"

func TestQuirky(t *testing.T) {
	for in, want := range map[string]string{
		"a{width:100;color:ff0000}":                             "a{width:100px;color:#ff0000}",
		"a:hover{margin:1 2px -3 0 !important}":                 "a:hover{margin:1px 2px -3px 0 !important}",
		"@media print{a{height:5}} b{line-height:2;font:1 x}":   "@media print{a{height:5px}} b{line-height:2;font:1 x}",
		"a{color:123;color:1e3;color:fab;color:red;color:00f }": "a{color:#000123;color:#0001e3;color:#fab;color:red;color:#00000f }",
		"a{/* x:1 */width:/**/7;background:url(a;b:1) 5}":       "a{/* x:1 */width:/**/7px;background:url(a;b:1) 5}",
		"a{width:calc(1px*2);clip:rect(1,2 3,auto);left:'5'}":   "a{width:calc(1px*2);clip:rect(1px,2px 3px,auto);left:'5'}",
		"width:5":                        "width:5",
		"a{/* w */ top:1.5}b{top:+.5}c{": "a{/* w */ top:1.5px}b{top:+.5px}c{",
	} {
		if got := Quirky(in, false); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	if got := Quirky("width:5;x:1;color:abc", true); got != "width:5px;x:1;color:#abc" {
		t.Error(got)
	}
}

func FuzzQuirky(f *testing.F) {
	f.Add("a{width:1;/*")
	f.Add("}{:'\\")
	f.Fuzz(func(t *testing.T, s string) {
		once := Quirky(s, false)
		if Quirky(s, true); len(once) < len(s) {
			t.Error(once)
		}
	})
}
