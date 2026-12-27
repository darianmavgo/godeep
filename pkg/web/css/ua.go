package css

// UserAgent is the default HTML stylesheet aligned with Blink's html.css.
const UserAgent = `
html { display: block; }
:root { view-transition-name: root; }
body { display: block; margin: 8px; }
p { display: block; margin-block-start: 1em; margin-block-end: 1em; margin-inline-start: 0; margin-inline-end: 0; }
div { display: block; }
article, aside, footer, header, hgroup, main, nav, search, section { display: block; }
marquee { display: inline-block; width: -webkit-fill-available; overflow: hidden; }
address { display: block; }
blockquote { display: block; margin-block-start: 1em; margin-block-end: 1em; margin-inline-start: 40px; margin-inline-end: 40px; }
figcaption { display: block; }
figure { display: block; margin-block-start: 1em; margin-block-end: 1em; margin-inline-start: 40px; margin-inline-end: 40px; }
q::before { content: open-quote; }
q::after { content: close-quote; }
center { display: block; text-align: -webkit-center; }
hr { display: block; overflow: hidden; margin-block-start: 0.5em; margin-block-end: 0.5em; margin-inline-start: auto; margin-inline-end: auto; border-style: inset; border-width: 1px; color: gray; }
video { object-fit: contain; }
audio:not([controls]) { display: none !important; }
audio { width: 300px; height: 54px; }
video, canvas, img { overflow: clip; overflow-clip-margin: content-box; }
iframe, embed, object, fencedframe { overflow: clip !important; overflow-clip-margin: content-box !important; }
h1 { display: block; font-size: 2em; margin-block-start: 0.67em; margin-block-end: 0.67em; margin-inline-start: 0; margin-inline-end: 0; font-weight: bold; }
h2 { display: block; font-size: 1.5em; margin-block-start: 0.83em; margin-block-end: 0.83em; margin-inline-start: 0; margin-inline-end: 0; font-weight: bold; }
h3 { display: block; font-size: 1.17em; margin-block-start: 1em; margin-block-end: 1em; margin-inline-start: 0; margin-inline-end: 0; font-weight: bold; }
h4 { display: block; margin-block-start: 1.33em; margin-block-end: 1.33em; margin-inline-start: 0; margin-inline-end: 0; font-weight: bold; }
h5 { display: block; font-size: 0.83em; margin-block-start: 1.67em; margin-block-end: 1.67em; margin-inline-start: 0; margin-inline-end: 0; font-weight: bold; }
h6 { display: block; font-size: 0.67em; margin-block-start: 2.33em; margin-block-end: 2.33em; margin-inline-start: 0; margin-inline-end: 0; font-weight: bold; }
table { display: table; box-sizing: border-box; border-spacing: 2px; border-collapse: separate; text-indent: initial; }
thead { display: table-header-group; vertical-align: middle; border-color: inherit; }
tbody { display: table-row-group; vertical-align: middle; border-color: inherit; }
tfoot { display: table-footer-group; vertical-align: middle; border-color: inherit; }
table > tr { vertical-align: middle; }
col { display: table-column; }
colgroup { display: table-column-group; }
tr { display: table-row; vertical-align: inherit; border-color: inherit; }
td, th { display: table-cell; vertical-align: inherit; }
td, th { padding: 1px; }
th { font-weight: bold; text-align: -internal-center; }
caption { display: table-caption; text-align: -webkit-center; }
ul, menu, dir { display: block; list-style-type: disc; margin-block-start: 1em; margin-block-end: 1em; padding-inline-start: 40px; }
ol { display: block; list-style-type: decimal; margin-block-start: 1em; margin-block-end: 1em; padding-inline-start: 40px; }
li { display: list-item; text-align: match-parent; }
:is(dir, dl, menu, ol, ul) dir, :is(dir, dl, menu, ol, ul) dl, :is(dir, dl, menu, ol, ul) menu, :is(dir, dl, menu, ol, ul) ol, :is(dir, dl, menu, ol, ul) ul { margin-block-start: 0; margin-block-end: 0; }
:is(dir, menu, ol, ul) dir, :is(dir, menu, ol, ul) menu, :is(dir, menu, ol, ul) ul { list-style-type: circle; }
:is(dir, menu, ol, ul) :is(dir, menu, ol, ul) dir, :is(dir, menu, ol, ul) :is(dir, menu, ol, ul) menu, :is(dir, menu, ol, ul) :is(dir, menu, ol, ul) ul { list-style-type: square; }
dd { display: block; margin-inline-start: 40px; }
dl { display: block; margin-block-start: 1em; margin-block-end: 1em; }
dt { display: block; }
form { display: block; margin-top: 0em; }
:is(table, thead, tbody, tfoot, tr) > form { display: none !important; }
label { cursor: default; }
fieldset { display: block; margin-inline: 2px; border: groove 2px threedface; padding-block: 0.35em 0.625em; padding-inline: 0.75em; min-inline-size: min-content; }
legend { display: block; padding-inline: 2px; }
legend[align=left i] { justify-self: left; }
legend[align=center i] { justify-self: center; }
legend[align=right i] { justify-self: right; }
button, input, select, textarea { display: inline-block; }
area, base, basefont, datalist, head, link, meta, noembed, noframes, param, rp, script, style, template, title { display: none; }
noscript, option, optgroup, [hidden]:not([hidden="until-found" i]) { display: none; }
[hidden="until-found" i] { content-visibility: hidden; }
input[type="hidden" i] { display: none !important; }
u, ins { text-decoration: underline; }
abbr[title], acronym[title] { text-decoration: dotted underline; }
strong, b { font-weight: bolder; }
i, cite, em, var, address, dfn { font-style: italic; }
tt, code, kbd, samp { font-family: monospace; }
pre, xmp, plaintext, listing { display: block; font-family: monospace; white-space: pre; margin-block: 1em; margin-inline: 0; }
mark { background-color: mark; color: marktext; }
big { font-size: larger; }
small { font-size: smaller; }
s, strike, del { text-decoration: line-through; }
sub { vertical-align: sub; font-size: smaller; }
sup { vertical-align: super; font-size: smaller; }
nobr { white-space: nowrap; }
:focus-visible { outline: auto 1px -webkit-focus-ring-color; }
html:focus-visible, body:focus-visible { outline: none; }
embed:focus-visible, iframe:focus-visible, object:focus-visible { outline: none; }
input[type="checkbox" i]:focus-visible, input[type="radio" i]:focus-visible { outline-offset: 2px; }
a:-webkit-any-link { color: -webkit-link; text-decoration: underline; cursor: pointer; }
a:-webkit-any-link:active { color: -webkit-activelink; }
a:-webkit-any-link:focus-visible { outline-offset: 1px; }
area:-webkit-any-link { cursor: pointer; }
ruby, rt { text-indent: 0; }
rt { line-height: normal; text-emphasis: none; }
ruby > rt { display: block; font-size: 50%; text-align: center; }
frameset, frame { display: block; }
frameset { border-color: inherit; }
iframe { border: 2px inset; }
fencedframe { border: 2px inset; object-fit: contain !important; object-position: 50% 50% !important; }
details { display: block; }
summary { display: block; }
details > summary:first-of-type { display: list-item; counter-increment: list-item 0; list-style: disclosure-closed inside; }
details[open] > summary:first-of-type { list-style-type: disclosure-open; }
address, blockquote, center, div, figure, figcaption, footer, form, header, hr,
legend, listing, main, p, plaintext, pre, summary, xmp, article, aside, h1, h2,
h3, h4, h5, h6, hgroup, nav, section, search, table, caption, colgroup, col,
thead, tbody, tfoot, tr, td, th, dir, dd, dl, dt, menu, ol, ul, li, bdi, output,
[dir=ltr i], [dir=rtl i], [dir=auto i] { unicode-bidi: isolate; }
bdo, bdo[dir] { unicode-bidi: isolate-override; }
textarea[dir=auto i], pre[dir=auto i] { unicode-bidi: plaintext; }
slot { display: contents; }
input, textarea, select, button { margin: 0; font: 13.3333333333px Arial; text-rendering: auto; color: fieldtext; letter-spacing: normal; word-spacing: normal; line-height: normal; text-transform: none; text-indent: 0; text-shadow: none; text-align: start; }
button, input[type="submit" i], input[type="button" i], input[type="reset" i] { box-sizing: border-box; padding-block: 1px; padding-inline: 6px; border: 2px outset buttonborder; background-color: buttonface; color: buttontext; text-align: center; }
input::placeholder, textarea::placeholder { color: #757575; }
input, textarea { cursor: text; }
input:autofill { background-image: none !important; background-color: light-dark(#e8f0fe, rgba(70,90,126,0.4)) !important; color: fieldtext !important; }
textarea { resize: both; }
input { padding-block: 1px; padding-inline: 2px; border: 2px inset light-dark(#767676, #858585); background-color: field; }
button, select, input[type="submit" i], input[type="button" i], input[type="reset" i], input[type="checkbox" i], input[type="radio" i], input[type="range" i], input[type="color" i] { cursor: default; }
input[type="submit" i], input[type="button" i], input[type="reset" i] { user-select: none; white-space: pre; }
input[type="hidden" i], input[type="image" i], input[type="file" i] { appearance: none; padding: initial; background-color: initial; border: initial; cursor: default; }
input[type="file" i] { align-items: baseline; color: inherit; text-align: start !important; text-overflow: ellipsis !important; white-space: pre; }
input[type="image" i] { cursor: pointer; }
input[type="search" i], input[type="checkbox" i], input[type="radio" i] { box-sizing: border-box; }
input[type="checkbox" i], input[type="radio" i] { padding: 0; border: 0; background-color: transparent; }
input[type="range" i] { padding: 0; border: 0; }
input[type="checkbox" i] { margin: 3px 3px 3px 4px; }
input[type="radio" i] { margin: 3px 3px 0 5px; }
input[type="password" i] { -webkit-text-security: disc !important; }
input[type="range" i] { margin: 2px; color: light-dark(#101010, #ffffff); }
input[type="range" i]:disabled { color: #c5c5c5; }
input[type="date" i], input[type="time" i], input[type="datetime-local" i], input[type="month" i], input[type="week" i] { cursor: default; padding: 0 0 0 1px; font-family: monospace; }
input[type="color" i] { box-sizing: border-box; width: 50px; height: 27px; border: 1px solid buttonborder; padding: 1px 2px; background-color: buttonface; color: buttontext; }
input::file-selector-button { box-sizing: border-box; appearance: auto; border: 2px outset buttonborder; padding: 1px 6px; margin-inline-end: 4px; background-color: buttonface; color: buttontext; text-align: center; white-space: nowrap; user-select: none; }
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
dialog:not([open]), [popover]:where(:not(:popover-open)) { display: none; }
dialog[open], [popover]:popover-open { display: block; }
dialog:modal::backdrop, [popover]:popover-open::backdrop { position: fixed; inset: 0; }
dialog:modal::backdrop { background-color: rgba(0,0,0,0.1); }
[popover]:popover-open::backdrop { pointer-events: none !important; background-color: transparent; }
[popover] { position: fixed; inset: 0; width: fit-content; height: fit-content; margin: auto; border: solid; padding: 0.25em; overflow: auto; color: canvastext; background-color: canvas; }
dialog { position: absolute; inset-inline-start: 0; inset-inline-end: 0; width: fit-content; height: fit-content; margin: auto; border: solid; padding: 1em; background-color: canvas; color: canvastext; }
dialog:modal { position: fixed; overflow: auto; inset-block-start: 0; inset-block-end: 0; max-width: calc(100% - 6px - 2em); max-height: calc(100% - 6px - 2em); visibility: visible; }
:not(:root):fullscreen { position: fixed !important; top: 0 !important; right: 0 !important; bottom: 0 !important; left: 0 !important; box-sizing: border-box !important; width: 100% !important; height: 100% !important; min-width: 0 !important; min-height: 0 !important; max-width: none !important; max-height: none !important; margin: 0 !important; transform: none !important; object-fit: contain; }
iframe:fullscreen { border: none !important; padding: 0 !important; }
:not(:root):fullscreen::backdrop { position: fixed; top: 0; right: 0; bottom: 0; left: 0; background-color: black; }
button, select, textarea, input:not([type="hidden" i], [type="image" i], [type="file" i]) { appearance: auto; }
select { box-sizing: border-box; border: 1px solid light-dark(#767676, #858585); background-color: field; white-space: pre; align-items: center; }
select:not([size]:not([size="1"]), [multiple]) { overflow: clip !important; overflow-clip-margin: content-box !important; }
select[size]:not([size="1"]), select[multiple] { white-space: nowrap; overflow-x: hidden; overflow-y: scroll; border-radius: 2px; align-items: flex-start; vertical-align: text-bottom; }
optgroup { font-weight: bolder; }
option { font-weight: normal; }
select[size] optgroup, select[multiple] optgroup { display: block; }
select[size] option, select[multiple] option { display: block; padding: 0 2px 1px; min-height: 1.2em; }
select[size] optgroup option, select[multiple] optgroup option { padding-inline-start: 20px; }
select[size="1"]:not([multiple]) option, select[size="1"]:not([multiple]) optgroup { display: none; }
select[size] option:checked, select[multiple] option:checked { background-color: light-dark(#cecece, #545454); }
button:disabled, input[type="submit" i]:disabled, input[type="button" i]:disabled, input[type="reset" i]:disabled, input[type="color" i]:disabled { color: rgba(16, 16, 16, 0.3); background-color: rgba(239, 239, 239, 0.3); }
input:disabled, textarea:disabled { cursor: default; color: light-dark(#545454, #aaaaaa); background-color: light-dark(rgba(239, 239, 239, 0.3), rgba(59, 59, 59, 0.3)); }
input[type="checkbox" i]:disabled, input[type="radio" i]:disabled, input[type="range" i]:disabled, input[type="file" i]:disabled, input[type="hidden" i]:disabled, input[type="image" i]:disabled { background-color: initial; }
select:disabled { opacity: 0.7; color: graytext; }
option:disabled, optgroup:disabled { color: light-dark(graytext, #aaa); }
button:disabled, input:disabled, textarea:disabled, select:disabled { border-color: rgba(118, 118, 118, 0.3); }
textarea { overflow-x: hidden; overflow-y: auto; padding: 2px; border: 1px solid light-dark(#767676, #858585); background-color: field; font-family: monospace; white-space: pre-wrap; overflow-wrap: break-word; }
textarea[wrap=off i] { white-space: pre; overflow-wrap: normal; }
input:not([type="range" i], [type="checkbox" i], [type="radio" i]) { overflow: clip !important; overflow-clip-margin: 0px !important; }
input[type="image" i] { overflow-clip-margin: content-box !important; }
[contenteditable]:not([contenteditable=false i]) { overflow-wrap: break-word; line-break: after-white-space; }
`

// ParseUserAgent parses UserAgent with a fresh declaration order.
func ParseUserAgent() (rules []Rule, nextOrder int) {
	return Parse(UserAgent, OriginUA, &nextOrder), nextOrder
}
