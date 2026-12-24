package fetch

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
)

// ErrUnsafePort is for an address whose port belongs to another service, such
// as mail, so that no page can have the browser talk to it.
var ErrUnsafePort = errors.New("fetch: the browser doesn't use this port (ERR_UNSAFE_PORT)")

// restrictedPorts is kRestrictedPorts of net/base/port_util.cc.
var restrictedPorts = []int{0, 1, 7, 9, 11, 13, 15, 17, 19, 20, 21, 22, 23, 25, 37, 42, 43, 53, 69, 77, 79, 87, 95, 101, 102, 103, 104, 109, 110, 111, 113, 115, 117, 119, 123,
	135, 137, 139, 143, 161, 179, 389, 427, 465, 512, 513, 514, 515, 526, 530, 531, 532, 540, 548, 554, 556, 563, 587, 601, 636, 989, 990, 993, 995,
	1719, 1720, 1723, 2049, 3659, 4045, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669, 6697, 10080}

// SafePort is nil unless u has a port that browsers refuse, over HTTP and for
// WebSockets.
func SafePort(u *url.URL) error {
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || slices.Contains(restrictedPorts, n) {
			return ErrUnsafePort
		}
	}
	return nil
}
