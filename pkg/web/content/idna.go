package content

import "golang.org/x/net/idna"

// hostNames writes the hosts of URLs in ASCII with the options that Chromium
// gives ICU for them in url/url_idna_icu.cc: hyphens, empty labels and long
// ones are let through.
var hostNames = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.StrictDomainName(false), idna.CheckHyphens(false))
