package css

// UserAgent is the default HTML stylesheet aligned with Blink's html.css.
const UserAgent = `
html, body, div, p, h1, h2, h3, h4, h5, h6,
ul, ol, dl, dt, dd, menu, dir, section, article, header, footer, nav, main, search, hgroup,
address, blockquote, pre, figure, figcaption, hr, form, aside, dialog,
details, summary, fieldset, legend, c-wiz { display: block; }
center { display: block; text-align: center; }
li { display: list-item; }
q::before { content: open-quote; }
q::after { content: close-quote; }
ul, menu, dir { list-style-type: disc; }
ol { list-style-type: decimal; }
ul ul, ol ul, menu ul, dir ul { list-style-type: circle; }
ul ul ul, ul ol ul, ol ul ul, ol ol ul { list-style-type: square; }
details > summary:first-of-type { display: list-item; list-style: disclosure-closed inside; }
details[open] > summary:first-of-type { list-style-type: disclosure-open; }
table { display: table; box-sizing: border-box; border-spacing: 2px; border-collapse: separate; }
caption { display: table-caption; text-align: center; }
col { display: table-column; }
colgroup { display: table-column-group; }
thead { display: table-header-group; vertical-align: middle; }
tbody { display: table-row-group; vertical-align: middle; }
tfoot { display: table-footer-group; vertical-align: middle; }
tr { display: table-row; vertical-align: inherit; }
td, th { display: table-cell; vertical-align: inherit; padding: 1px; }
th { font-weight: 700; text-align: center; }
area, base, basefont, datalist, head, link, meta, noembed, noframes, param, rp,
script, style, template, title, noscript, c-data, option, optgroup, [hidden] { display: none; }
input[type="hidden"] { display: none !important; }
span, a, em, strong, b, i, cite, var, dfn, code, tt, kbd, samp, small, big, sub, sup, u, ins, s, strike, del, label { display: inline; }
img, canvas, button, input, select, textarea { display: inline-block; }
iframe { border: 2px inset #eeeeee; }
input, textarea, select, button { font: 13.3333px Arial; line-height: normal; color: #000000; text-align: left; white-space: normal; word-break: normal; overflow-wrap: normal; }
button, input[type="submit"], input[type="button"], input[type="reset"] { box-sizing: border-box; padding: 1px 6px; border: 2px outset #767676; background-color: #efefef; text-align: center; }
input::placeholder, textarea::placeholder { color: #757575; }
input { padding: 1px 2px; border: 2px inset #767676; background-color: #ffffff; }
input[type="checkbox"], input[type="radio"], input[type="range"] { padding: 0; border: 0; background-color: transparent; }
input[type="checkbox"] { margin: 3px 3px 3px 4px; }
input[type="radio"] { margin: 3px 3px 0 5px; }
input[type="range"] { margin: 2px; }
input, button, select { appearance: auto; }
select { box-sizing: border-box; border: 1px solid #767676; background-color: #ffffff; white-space: nowrap; }
select[size], select[multiple] { overflow-x: hidden; overflow-y: scroll; }
select[size] option, select[multiple] option, select[size] optgroup, select[multiple] optgroup { display: block; padding: 0 2px 1px; min-height: 1.2em; }
select[size="1"]:not([multiple]) option, select[size="1"]:not([multiple]) optgroup { display: none; }
option:checked { background-color: #cecece; }
button:disabled, input:disabled, textarea:disabled, select:disabled, option:disabled { color: rgba(16, 16, 16, 0.3); }
button:disabled, input:disabled, textarea:disabled, select:disabled { border-color: rgba(118, 118, 118, 0.3); }
textarea { overflow-x: hidden; overflow-y: auto; padding: 2px; border: 1px solid #767676; background-color: #ffffff; font-family: monospace; white-space: pre-wrap; }
h1 { font-size: 2em; font-weight: 700; margin: 0.67em 0; }
h2 { font-size: 1.5em; font-weight: 700; margin: 0.83em 0; }
h3 { font-size: 1.17em; font-weight: 700; margin: 1em 0; }
h4 { font-weight: 700; margin: 1.33em 0; }
h5 { font-size: 0.83em; font-weight: 700; margin: 1.67em 0; }
h6 { font-size: 0.67em; font-weight: 700; margin: 2.33em 0; }
p { margin: 1em 0; }
ul, ol, menu, dir { margin: 1em 0; padding-left: 40px; }
dl { margin: 1em 0; }
dd { margin-left: 40px; }
ul ul, ul ol, ol ul, ol ol, dl ul, dl ol, ul dl, ol dl, dl dl { margin-top: 0; margin-bottom: 0; }
blockquote { margin: 1em 40px; }
figure { margin: 1em 40px; }
pre { font-family: monospace; white-space: pre; margin: 1em 0; }
tt, code, kbd, samp { font-family: monospace; }
b, strong { font-weight: bolder; }
i, cite, em, var, address, dfn { font-style: italic; }
u, ins { text-decoration: underline; }
s, strike, del { text-decoration: line-through; }
small { font-size: smaller; }
big { font-size: larger; }
sub { vertical-align: sub; font-size: smaller; }
sup { vertical-align: super; font-size: smaller; }
body { margin: 8px; }
a[href] { color: #0000ee; text-decoration: underline; }
hr { border: 1px inset #808080; margin: 0.5em 0; }
`

// ParseUserAgent parses UserAgent with a fresh declaration order.
func ParseUserAgent() (rules []Rule, nextOrder int) {
	return Parse(UserAgent, OriginUA, &nextOrder), nextOrder
}
