package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

func TestGridAlignmentAndPlacementProperties(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><head><style>
		.g {
			display: grid;
			justify-items: center;
			align-items: end;
			grid-template-rows: minmax(0, 1fr);
		}
		.p {
			display: grid;
			place-items: center start;
		}
		.item {
			justify-self: end;
			grid-row: 2 / 4;
			grid-area: 1 / 1;
		}
		.ps {
			place-self: end center;
		}
	</style></head><body>
		<div id="g" class="g"><div id="item" class="item"></div></div>
		<div id="p" class="p"><div id="ps" class="ps"></div></div>
	</body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := NewRuleSet(rules).Apply(doc)

	gEl := doc.ByID("g")
	pEl := doc.ByID("p")
	itemEl := doc.ByID("item")
	psEl := doc.ByID("ps")

	if got := styles[gEl].JustifyItems; got != "center" {
		t.Fatalf(".g JustifyItems = %q, want center", got)
	}
	if got := styles[gEl].AlignItems; got != "flex-end" {
		t.Fatalf(".g AlignItems = %q, want flex-end", got)
	}
	if got := styles[gEl].GridTemplateRows; got != "minmax(0, 1fr)" {
		t.Fatalf(".g GridTemplateRows = %q, want minmax(0, 1fr)", got)
	}
	if got := styles[pEl].AlignItems; got != "center" {
		t.Fatalf(".p AlignItems = %q, want center", got)
	}
	if got := styles[pEl].JustifyItems; got != "flex-start" {
		t.Fatalf(".p JustifyItems = %q, want flex-start", got)
	}
	if got := styles[itemEl].JustifySelf; got != "flex-end" {
		t.Fatalf(".item JustifySelf = %q, want flex-end", got)
	}
	if st := styles[itemEl]; st.GridRowStart != "1" || st.GridRowEnd != "auto" || st.GridColumnStart != "1" || st.GridColumnEnd != "auto" {
		t.Fatalf(".item is in rows %s / %s, columns %s / %s, want 1 / auto for both", st.GridRowStart, st.GridRowEnd, st.GridColumnStart, st.GridColumnEnd)
	}
	if got := styles[psEl].AlignSelf; got != "flex-end" {
		t.Fatalf(".ps AlignSelf = %q, want flex-end", got)
	}
	if got := styles[psEl].JustifySelf; got != "center" {
		t.Fatalf(".ps JustifySelf = %q, want center", got)
	}
}

func TestQuirksModeFormMarginBottom(t *testing.T) {
	// Quirks mode (no <!DOCTYPE>): form has margin-bottom: 1em per Blink quirks.css.
	quirksDoc, err := dom.ParseString(`<html><body><form id="f1"></form><form id="f2" style="margin-bottom:0"></form></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	qRules := Parse(UserAgent+QuirkySheet, OriginUA, &order)
	qStyles := NewRuleSet(qRules).Apply(quirksDoc)
	f1 := quirksDoc.ByID("f1")
	f2 := quirksDoc.ByID("f2")
	if qStyles[f1].Margin[2].Unit != UnitEm || qStyles[f1].Margin[2].Value != 1 {
		t.Fatalf("quirks form margin-bottom = %+v, want 1em", qStyles[f1].Margin[2])
	}
	if qStyles[f2].Margin[2].Unit != UnitPx || qStyles[f2].Margin[2].Value != 0 {
		t.Fatalf("quirks overridden form margin-bottom = %+v, want 0px", qStyles[f2].Margin[2])
	}

	// Standards mode (<!DOCTYPE html>): form has margin-bottom: 0.
	stdDoc, err := dom.ParseString(`<!doctype html><html><body><form id="f1"></form></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	order2 := 0
	sRules := Parse(UserAgent, OriginUA, &order2)
	sStyles := NewRuleSet(sRules).Apply(stdDoc)
	sf1 := stdDoc.ByID("f1")
	if sStyles[sf1].Margin[2].Value != 0 {
		t.Fatalf("standards form margin-bottom = %+v, want 0", sStyles[sf1].Margin[2])
	}
}

func TestGridRowSizes(t *testing.T) {
	for in, want := range map[string]string{
		`"a""b""c"1fr"d"`: "auto auto 1fr auto", `"a" 10px "b" minmax(0, 1fr)`: "10px minmax(0, 1fr)", `10px 1fr`: "10px 1fr",
		`[x] "a" [y] "b" 5px [z]`: "[x] auto [y] 5px [z]", `'a' 'b'`: "auto auto", `[x y]"a"2px[z]"b"`: "[x y] 2px[z] auto",
	} {
		if got := gridRowSizes(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}
