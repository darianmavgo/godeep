package content

import (
	"strings"
	"testing"
)

// How high the rows of a table are that has more room than they need, or cells of several
// rows. The answers are those of Chromium 162.
func TestTableSpareHeight(t *testing.T) {
	const page = `<!doctype html><style>table{border-spacing:0;height:200px;margin:0} td,th{padding:0;font:10px/10px monospace} .g table{border-spacing:2px 4px}</style><body><script>
const t = {
 plain: "<tr><td>a<tr><td>b<br>b",
 fixedRow: "<tr style='height:20px'><td>a<tr><td>b",
 fixedCell: "<tr><td style='height:20px'>a<tr><td>b",
 allFixed: "<tr style='height:20px'><td>a<tr style='height:40px'><td>b",
 filler: "<thead style='height:21px'><tr><th>h<tbody><tr style='height:0px'><td><tr style='height:20px'><td>a<tr style='height:20px'><td>b<tr style='height:0px'><td>",
 autoFiller: "<thead style='height:21px'><tr><th>h<tbody><tr style='height:0px'><td><tr style='height:20px'><td>a<tr><td>",
 emptyFree: "<tr style='height:20px'><td>a<tr><td><tr><td>",
 bodies: "<tbody><tr><td>a<tbody><tr><td>b<br>b<tfoot><tr><td>f",
 fixedBody: "<tbody style='height:50px'><tr><td>a<tbody><tr><td>b",
 percentBody: "<tbody style='height:50%'><tr><td>a<tr><td>c<tbody><tr><td>b",
 percentRow: "<tr style='height:50%'><td>a<tr><td>b<tr><td>c",
 percentCell: "<tr><td style='height:75%'>a<tr><td>b",
 percentAll: "<tr style='height:20%'><td>a<tr style='height:30%'><td>b",
 onlyHead: "<thead><tr><th>h<tfoot style='height:30px'><tr><td>f",
 headFixed: "<thead style='height:30px'><tr><th>h<tr><th>i<tbody><tr><td>b",
 span: "<tr><td rowspan=2 style='height:80px'>a<td>x<tr><td>y",
 spanFixed: "<tr><td rowspan=3 style='height:90px'>a<td>x<tr style='height:20px'><td>y<tr><td>z",
 spanInner: "<tr><td rowspan=3 style='height:90px'>a<td>x<td>x<tr><td rowspan=2>y<td>v<tr><td>z",
 spanEmpty: "<tr><td rowspan=2 style='height:90px'>a<tr>",
 minRow: "<tr style='min-height:50px'><td>a<tr><td>b",
};
const out = [], auto = /^span|^headFixed|^percent/;
for (const cls of ["", "g"]) for (const [k, v] of Object.entries(t)) for (const h of auto.test(k) ? ["", "auto"] : [""]) {
  const d = document.createElement("div"); d.className = cls; d.innerHTML = "<table" + (h ? " style='height:auto'" : "") + ">" + v + "</table>"; document.body.append(d);
  out.push(cls + k + h + ": " + [...d.querySelectorAll("tr")].map((r) => Math.round(r.getBoundingClientRect().height)).join(" ") + " = " + Math.round(d.firstChild.getBoundingClientRect().height)); d.remove();
}
said = out.join("\n");
</script>
`
	const want = `plain: 67 133 = 200
fixedRow: 20 180 = 200
fixedCell: 20 180 = 200
allFixed: 67 133 = 200
filler: 21 70 20 20 70 = 200
autoFiller: 21 0 20 159 = 200
emptyFree: 20 90 90 = 200
bodies: 63 127 10 = 200
fixedBody: 50 150 = 200
percentBody: 50 50 100 = 200
percentBodyauto: 10 10 10 = 30
percentRow: 100 50 50 = 200
percentRowauto: 10 10 10 = 30
percentCell: 150 50 = 200
percentCellauto: 10 10 = 20
percentAll: 80 120 = 200
percentAllauto: 10 10 = 20
onlyHead: 170 30 = 200
headFixed: 15 15 170 = 200
headFixedauto: 15 15 10 = 40
span: 100 100 = 200
spanauto: 40 40 = 80
spanFixed: 90 20 90 = 200
spanFixedauto: 35 20 35 = 90
spanInner: 22 156 22 = 200
spanInnerauto: 10 70 10 = 90
spanEmpty: 0 200 = 200
spanEmptyauto: 0 90 = 90
minRow: 100 100 = 200
gplain: 63 125 = 200
gfixedRow: 20 168 = 200
gfixedCell: 20 168 = 200
gallFixed: 63 125 = 200
gfiller: 21 58 20 20 58 = 200
gautoFiller: 21 0 20 139 = 200
gemptyFree: 20 82 82 = 200
gbodies: 58 116 10 = 200
gfixedBody: 50 138 = 200
gpercentBody: 45 45 94 = 200
gpercentBodyauto: 10 10 10 = 46
gpercentRow: 96 44 44 = 200
gpercentRowauto: 10 10 10 = 46
gpercentCell: 144 44 = 200
gpercentCellauto: 10 10 = 32
gpercentAll: 75 113 = 200
gpercentAllauto: 10 10 = 32
gonlyHead: 158 30 = 200
gheadFixed: 13 13 158 = 200
gheadFixedauto: 13 13 10 = 52
gspan: 94 94 = 200
gspanauto: 38 38 = 88
gspanFixed: 82 20 82 = 200
gspanFixedauto: 31 20 31 = 98
gspanInner: 22 139 22 = 200
gspanInnerauto: 10 62 10 = 98
gspanEmpty: 0 188 = 200
gspanEmptyauto: 0 86 = 98
gminRow: 94 94 = 200`
	p, err := LoadHTML(t.Context(), "https://a.test/", page, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	said, err := p.EvalV8(t.Context(), "said")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(said, "\n")
	for i, l := range strings.Split(want, "\n") {
		if i >= len(got) || got[i] != l {
			t.Errorf("want %s\n got %s", l, append(got, make([]string, 99)...)[i])
		}
	}
}
