package css

import (
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestMediaCalcNestedAndFailClosed(t *testing.T) {
	cases := []struct {
		query string
		vw    float64
		vh    float64
		dark  bool
		want  bool
	}{
		// Wikipedia Vector 2022 mobile breakpoint with calc() inside parens.
		{"(max-width: calc(640px - 1px))", 1280, 720, false, false},
		{"(max-width: calc(640px - 1px))", 639, 720, false, true},
		{"screen and (min-width: calc(600px + 40px))", 1280, 720, false, true},
		{"screen and (min-width: calc(600px + 40px))", 600, 720, false, false},
		// Media Queries L4 nested negation and 'or'.
		{"not (max-width: 720px)", 1280, 720, false, true},
		{"not (max-width: 720px)", 600, 720, false, false},
		{"((min-width: 1400px) or (max-width: 500px))", 1280, 720, false, false},
		{"((min-width: 1000px) or (max-width: 500px))", 1280, 720, false, true},
		// Unparseable width length must fail closed, not silently match.
		{"(max-width: unknownunit)", 1280, 720, false, false},
		{"(min-width: unknownunit)", 1280, 720, false, false},
	}
	for _, tc := range cases {
		if got := EvalMediaFor(tc.query, tc.vw, tc.vh, tc.dark); got != tc.want {
			t.Errorf("EvalMediaFor(%q, %.0f, %.0f, %v) = %v, want %v", tc.query, tc.vw, tc.vh, tc.dark, got, tc.want)
		}
	}
}

func TestDisplayFloatClearAlignSelf(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader(`<!doctype html><html><body>
		<div id="fl" style="float: right; clear: both"></div>
		<div id="log" style="float: inline-end; clear: inline-start"></div>
		<div id="as" style="align-self: flex-end"></div>
		<div id="fr" style="display: flow-root"></div>
		<div id="ct" style="display: contents"></div>
		<div id="it" style="display: inline-table"></div>
		<div id="trg" style="display: table-row-group"></div>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	ua, ord := ParseUserAgent()
	styles := Apply(doc, ua)
	_ = ord

	if got := styles[doc.ByID("fl")]; got.Float != "right" || got.Clear != "both" {
		t.Fatalf("fl: got float=%q clear=%q, want right/both", got.Float, got.Clear)
	}
	if got := styles[doc.ByID("log")]; got.Float != "right" || got.Clear != "left" {
		t.Fatalf("log: got float=%q clear=%q, want right/left", got.Float, got.Clear)
	}
	if got := styles[doc.ByID("as")]; got.AlignSelf != "flex-end" {
		t.Fatalf("as: got align-self=%q, want flex-end", got.AlignSelf)
	}
	if got := styles[doc.ByID("fr")]; got.Display != "block" {
		t.Fatalf("fr: got display=%q, want block", got.Display)
	}
	if got := styles[doc.ByID("ct")]; got.Display != "contents" {
		t.Fatalf("ct: got display=%q, want contents", got.Display)
	}
	if got := styles[doc.ByID("it")]; got.Display != "inline-table" {
		t.Fatalf("it: got display=%q, want inline-table", got.Display)
	}
	if got := styles[doc.ByID("trg")]; got.Display != "table-row-group" {
		t.Fatalf("trg: got display=%q, want table-row-group", got.Display)
	}
}
