package css

// UserAgent is the default HTML stylesheet aligned with Blink's html.css.
const UserAgent = `
html, body, div, p, h1, h2, h3, h4, h5, h6,
ul, ol, dl, dt, dd, menu, dir, section, article, header, footer, nav, main, search, hgroup,
address, blockquote, pre, figure, figcaption, hr, form, aside, dialog,
details, summary, fieldset, legend, c-wiz { display: block; }
center { display: block; text-align: -webkit-center; }
li { display: list-item; }
:focus-visible { outline: auto 1px -webkit-focus-ring-color; }
html:focus-visible, body:focus-visible, iframe:focus-visible { outline: none; }
input[type="checkbox"]:focus-visible, input[type="radio"]:focus-visible { outline-offset: 2px; }
ruby, rt { text-indent: 0; }
rt { line-height: normal; }
ruby > rt { display: block; font-size: 50%; text-align: center; }
abbr[title], acronym[title] { text-decoration: dotted underline; }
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
audio:not([controls]) { display: none !important; }
audio { width: 300px; height: 54px; }
span, a, em, strong, b, i, cite, var, dfn, code, tt, kbd, samp, small, big, sub, sup, u, ins, s, strike, del, label { display: inline; }
button, input, select, textarea { display: inline-block; }
slot { display: contents; }
iframe { border: 2px inset #eeeeee; }
input, textarea, select, button { font: 13.3333px Arial; line-height: normal; color: fieldtext; text-align: start; white-space: normal; word-break: normal; overflow-wrap: normal; text-indent: 0; }
button, input[type="submit"], input[type="button"], input[type="reset"] { box-sizing: border-box; padding: 1px 6px; border: 2px outset light-dark(#000, #858585); background-color: light-dark(#f0f0f0, #6b6b6b); color: buttontext; text-align: center; }
input::placeholder, textarea::placeholder { color: #757575; }
input, textarea { cursor: text; }
input:autofill { background-image: none !important; background-color: light-dark(#e8f0fe, rgba(70,90,126,0.4)) !important; color: fieldtext !important; }
textarea { resize: both; }
button, select, label, input[type="submit"], input[type="button"], input[type="reset"], input[type="checkbox"], input[type="radio"], input[type="range"], input[type="file"], input[type="color"], input[type="image"] { cursor: default; }
a:any-link, area:any-link, input[type="image"] { cursor: pointer; }
input[type="image"] { border: 0; padding: 0; background-color: transparent; }
html { view-transition-name: root; }
input { padding: 1px 2px; border: 2px inset light-dark(#767676, #858585); background-color: field; }
input[type="checkbox"], input[type="radio"], input[type="range"] { padding: 0; border: 0; background-color: transparent; }
input[type="checkbox"] { margin: 3px 3px 3px 4px; }
input[type="radio"] { margin: 3px 3px 0 5px; }
input[type="range"] { margin: 2px; }
input[type="date"], input[type="time"], input[type="datetime-local"], input[type="month"], input[type="week"] { padding: 0 0 0 1px; font-family: monospace; }
input[type="color"] { box-sizing: border-box; width: 50px; height: 27px; border: 1px solid #000; padding: 1px 2px; background-color: #f0f0f0; }
input[type="file"] { padding: 0; border: 0; background-color: transparent; color: inherit; }
input::file-selector-button { box-sizing: border-box; appearance: auto; border: 2px outset #767676; padding: 1px 6px; margin-inline-end: 4px; background-color: #efefef; color: #000; white-space: pre; }
input:disabled::file-selector-button { color: rgba(16, 16, 16, 0.3); background-color: rgba(239, 239, 239, 0.3); border-color: rgba(118, 118, 118, 0.3); }
input::-webkit-slider-runnable-track { display: block; box-sizing: border-box; }
input::-webkit-inner-spin-button { display: inline-block; appearance: auto; }
input::-webkit-slider-thumb { display: block; box-sizing: border-box; appearance: auto; }
input::-webkit-color-swatch-wrapper { box-sizing: border-box; padding: 4px 2px; }
input::-webkit-color-swatch { border: 1px solid #777; }
progress::-webkit-progress-bar { box-sizing: border-box; width: 100%; height: 100%; background-color: #808080; }
progress::-webkit-progress-value { box-sizing: border-box; height: 100%; background-color: #008000; }
progress, meter { display: inline-block; box-sizing: border-box; height: 1em; width: 10em; vertical-align: -0.2em; appearance: auto; }
meter { width: 5em; }
fieldset { margin: 0 2px; border: 2px groove threedface; padding: 0.35em 0.75em 0.625em; }
legend { padding: 0 2px; }
video { object-fit: contain; }
mark { background-color: #ffff00; color: #000000; }
dialog:not([open]), [popover]:where(:not(:popover-open)) { display: none; }
dialog[open], [popover]:popover-open { display: block; }
dialog::backdrop, [popover]::backdrop { position: fixed; top: 0; right: 0; bottom: 0; left: 0; }
dialog:modal::backdrop { background-color: rgba(0,0,0,0.1); }
[popover]::backdrop { pointer-events: none !important; }
[popover] { position: fixed; top: 0; right: 0; bottom: 0; left: 0; width: fit-content; height: fit-content; margin: auto; border: solid; padding: 0.25em; overflow: auto; color: canvastext; background-color: canvas; }
dialog { position: absolute; left: 0; right: 0; width: fit-content; height: fit-content; margin: auto; border: solid; padding: 1em; background-color: canvas; color: canvastext; }
dialog:modal { position: fixed; overflow: auto; top: 0; bottom: 0; max-width: calc(100% - 6px - 2em); max-height: calc(100% - 6px - 2em); visibility: visible; }
:not(:root):fullscreen { position: fixed !important; top: 0 !important; right: 0 !important; bottom: 0 !important; left: 0 !important; box-sizing: border-box !important; width: 100% !important; height: 100% !important; min-width: 0 !important; min-height: 0 !important; max-width: none !important; max-height: none !important; margin: 0 !important; transform: none !important; object-fit: contain; }
iframe:fullscreen { border: none !important; padding: 0 !important; }
:not(:root):fullscreen::backdrop { position: fixed; top: 0; right: 0; bottom: 0; left: 0; background-color: black; }
input, button, select, textarea { appearance: auto; }
select { box-sizing: border-box; border: 1px solid light-dark(#767676, #858585); background-color: field; white-space: nowrap; }
select[size], select[multiple] { overflow-x: hidden; overflow-y: scroll; }
select[size] option, select[multiple] option, select[size] optgroup, select[multiple] optgroup { display: block; padding: 0 2px 1px; min-height: 1.2em; }
select[size="1"]:not([multiple]) option, select[size="1"]:not([multiple]) optgroup { display: none; }
option:checked { background-color: light-dark(#cecece, #545454); }
button:disabled, input[type="submit"]:disabled, input[type="button"]:disabled, input[type="reset"]:disabled, input[type="color"]:disabled { color: rgba(16, 16, 16, 0.3); background-color: rgba(239, 239, 239, 0.3); }
input:disabled, textarea:disabled { color: light-dark(#545454, #aaaaaa); background-color: light-dark(rgba(239, 239, 239, 0.3), rgba(59, 59, 59, 0.3)); }
input[type="checkbox"]:disabled, input[type="radio"]:disabled, input[type="range"]:disabled, input[type="file"]:disabled { background-color: transparent; }
select:disabled { opacity: 0.7; color: graytext; }
option:disabled { color: graytext; }
button:disabled, input:disabled, textarea:disabled, select:disabled { border-color: rgba(118, 118, 118, 0.3); }
textarea { overflow-x: hidden; overflow-y: auto; padding: 2px; border: 1px solid light-dark(#767676, #858585); background-color: field; font-family: monospace; white-space: pre-wrap; overflow-wrap: break-word; }
textarea[wrap=off i] { white-space: pre; }
[contenteditable]:not([contenteditable=false i]) { overflow-wrap: break-word; }
h1 { font-size: 2em; font-weight: 700; margin: 0.67em 0; }
h2 { font-size: 1.5em; font-weight: 700; margin: 0.83em 0; }
h3 { font-size: 1.17em; font-weight: 700; margin: 1em 0; }
h4 { font-weight: 700; margin: 1.33em 0; }
h5 { font-size: 0.83em; font-weight: 700; margin: 1.67em 0; }
h6 { font-size: 0.67em; font-weight: 700; margin: 2.33em 0; }
p { margin: 1em 0; }
ul, ol, menu, dir { margin: 1em 0; padding-inline-start: 40px; }
dl { margin: 1em 0; }
dd { margin-inline-start: 40px; }
bdo { unicode-bidi: bidi-override; }
address, blockquote, center, div, figure, figcaption, footer, form, header, hr,
legend, listing, main, p, plaintext, pre, summary, xmp, article, aside, h1, h2,
h3, h4, h5, h6, hgroup, nav, section, search, table, caption, colgroup, col,
thead, tbody, tfoot, tr, td, th, dir, dd, dl, dt, menu, ol, ul, li, bdi, output { unicode-bidi: isolate; }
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
hr { color: #808080; border: 1px inset; margin: 0.5em auto; }
`

// ParseUserAgent parses UserAgent with a fresh declaration order.
func ParseUserAgent() (rules []Rule, nextOrder int) {
	return Parse(UserAgent, OriginUA, &nextOrder), nextOrder
}
