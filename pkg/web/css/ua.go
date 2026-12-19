package css

// UserAgent is the default sheet: block boxes for the common HTML elements,
// a handful of margins, link color, and monospace for code. It is intentionally
// smaller than a browser's html.css.
const UserAgent = `
html, body, div, p, h1, h2, h3, h4, h5, h6,
ul, ol, li, section, article, header, footer, nav, main,
blockquote, pre, figure, figcaption, hr, form, aside, dialog,
details, summary, c-wiz { display: block; }
table { display: table; }
thead, tbody, tfoot { display: block; }
tr { display: table-row; }
td, th { display: table-cell; padding: 2px 4px; }
th { font-weight: 700; }
head, style, script, link, meta, title, template, noscript, c-data, option, optgroup, [hidden] { display: none; }
span, a, em, strong, b, i, code, small, label { display: inline; }
img, canvas, button, input, select, textarea { display: inline-block; }
button { padding: 4px 10px; border: 1px solid #999; background-color: #f0f0f0; text-align: center; }
input, textarea { padding: 4px 6px; border: 1px solid #999; background-color: #ffffff; }
h1 { font-size: 2em; font-weight: 700; margin: 0.67em 0; }
h2 { font-size: 1.5em; font-weight: 700; margin: 0.75em 0; }
h3 { font-size: 1.17em; font-weight: 700; margin: 0.83em 0; }
h4, h5, h6 { font-weight: 700; margin: 1.12em 0; }
p { margin: 1em 0; }
ul, ol { margin: 1em 0; padding-left: 40px; }
blockquote { margin: 1em 40px; }
pre { font-family: monospace; white-space: pre; margin: 1em 0; }
code { font-family: monospace; }
b, strong { font-weight: 700; }
body { margin: 8px; }
a[href] { color: #0000ee; }
hr { border: 1px solid #808080; margin: 0.5em 0; }
`

// ParseUserAgent parses UserAgent with a fresh declaration order.
func ParseUserAgent() (rules []Rule, nextOrder int) {
	return Parse(UserAgent, OriginUA, &nextOrder), nextOrder
}
