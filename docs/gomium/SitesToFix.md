# Sites that still need fixing in Gomium

Pages that a person has opened and that did not work or look right. One row for each fault. Remove a row when the site has been seen to work on the Mac; what Gomium can do is in the progress table (`docs/Progress.md`).

Rules: no script signs in, answers a check for people, or loads a site that refuses Gomium. Find the cause on a local page.

| Site | Seen | Fault | Cause | State |
|---|---|---|---|---|
| dash.cloudflare.com/login | 2026-12-24, c2ed58dd | No Turnstile box, "Complete the Turnstile verification and try again", Sign in stays grey | Events that the browser sends itself had `isTrusted` false, so Turnstile did not listen to its own frame | Fixed; the box works on a local page with Cloudflare's test keys. Not seen on the Mac. A real key may still refuse Gomium |
| dash.cloudflare.com/login | 2026-12-24, c2ed58dd | Gaps between words too wide in small text, and one before commas | On a display with 2 pixels for each CSS pixel, a font with an `opsz` axis (Inter) was drawn in a narrower cut than it was measured in | Fixed; as wide as in Chrome 159 with Inter on the PC. Not seen on the Mac |
| accounts.google.com | 2026-12-24, 3efa179a | "Couldn't sign you in. This browser or app may not be secure" | Google refuses the browser; Gomium goes there under its own name | Open |
