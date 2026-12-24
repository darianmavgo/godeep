# gapcheck: finding by machine where Gomium isn't Chromium

`tools/gapcheck` makes up pages with thousands of questions, opens them in Chromium 162.0.8227.0 and in
Gomium's mode `chromium162`, and lists where the answers differ. Nobody has to look at it. The pages come
from this computer, and neither browser reaches another one.

```
go build -o bin/gapcheck.exe ./tools/gapcheck
bin/gapcheck.exe -sites DIR                 # all suites; DIR has the saved sites (docs/os/BrowserLogs.md), needed once
bin/gapcheck.exe -suite css -only css-01    # some pages of one
bin/gapcheck.exe -suite boxes -seed 7 -n 5000
```

| Suite | Questions | List |
|---|---|---|
| `css` | declarations that two or more saved sites have, and for every property of Chromium its keywords and 30 values of all kinds: is it taken, how does the style read back, what is computed | `bin/gapcheck/css.txt` |
| `values` | the same of the 7,700 values that the web platform tests in Chromium's source give a property as valid or not | `values.txt` |
| `members` | every member of 700 interfaces: is it there, what does it give, what after 12 odd values were set, what for 14 lists of odd arguments | `members.txt` |
| `boxes` | small random pages of the declarations that sites use most, in the font Ahem: where is every box. What differs by more than 0.6 px is cut down to the smallest page that still differs | `boxes.txt` |

A list has the worst kind of difference first, then what the most saved sites have. "sites 30, 45" is: 30 sites
have just this declaration, 45 the property. For members the numbers count scripts that say `.name`, which may
be another object's; if several interfaces have the name, or scripts use it for their own things, the first number is 0.

Chromium's answers are kept in `bin/gapcheck/chromium` and hold as long as the page and Chromium's version are the
same, so a second run asks Gomium alone and takes seconds. Chromium is asked twice; what it doesn't answer the same
both times is left out. Every page runs in Gomium in a process that may crash or hang without costing the others
(`broken:` in the list).

What it doesn't see: anything that needs a person's click or key, colors and pictures (`tools/webref`), text in
other fonts than Ahem, requests (`tools/modecheck`), and members that would leave the page or wait for a person
(`never` in `members.js`).
