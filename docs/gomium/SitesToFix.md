# Sites that still need fixing in Gomium

Pages that a person has opened and that did not work or look right. One row for each fault. Remove a row when the site has been seen to work on the Mac; what Gomium can do is in the progress table (`docs/Progress.md`).

Rules: no script signs in, answers a check for people, or loads a site that refuses Gomium. Find the cause on a local page.

| Site | Seen | Fault | Cause | State |
|---|---|---|---|---|
| dash.cloudflare.com/login | 2026-12-24, c2ed58dd | No Turnstile box, "Complete the Turnstile verification and try again", Sign in stays grey | Events that the browser sends itself had `isTrusted` false, so Turnstile did not listen to its own frame | Fixed; the box works on a local page with Cloudflare's test keys. Not seen on the Mac. A real key may still refuse Gomium |
| dash.cloudflare.com/login | 2026-12-24, c2ed58dd | Gaps between words too wide in small text, and one before commas | On a display with 2 pixels for each CSS pixel, a font with an `opsz` axis (Inter) was drawn in a narrower cut than it was measured in | Fixed; as wide as in Chrome 159 with Inter on the PC. Not seen on the Mac |
| accounts.google.com | 2026-12-24, 3efa179a | "Couldn't sign you in. This browser or app may not be secure" | Google refuses the browser; Gomium goes there under its own name. In a comparison with Chromium 162 the same day, Google chose its older sign-in flow for Gomium before any script of the page had run | Open. See "Google" below |

## Google

What Google has published about browsers in which people may sign in (read 2026-12-24):

- [Sign in with a supported browser](https://support.google.com/accounts/answer/7675428) names Chrome, Safari, Firefox, Opera and Edge. Google may stop browsers without JavaScript, with extensions that aren't supported, driven by automation, or embedded in another app.
- [Guidance to developers, 2020](https://developers.googleblog.com/en/guidance-to-developers-affected-by-our-effort-to-block-less-secure-browsers-and-applications/): a browser says clearly in its User-Agent what it is and does not use the one of another browser, supports web standards reasonably completely, does not change the traffic, and has no automation. The header `Google-Accounts-Check-OAuth-Login: true` only shows developers whether they would be blocked.
- Those pages describe no form, contact or review by which a new browser is accepted.
- An app can sign a person in through a supported browser, or with a [code that they enter on another device](https://developers.google.com/identity/protocols/oauth2/limited-input-device). The second allows only name and email, files that the app made itself, and YouTube; not Gmail.

Conclusion: what is left is most likely that Google does not know Gomium's name, or how its connection looks. This is a guess: Google does not say why it refuses. On 2026-12-24 Darian decided that no site has settings of its own: accounts.google.com gets the name of the chosen mode, which is Chromium's in `chromium162` and Gomium's in `gomium162`. Google's guidance above asks for a browser's own name; no sign-in has been tried since.
