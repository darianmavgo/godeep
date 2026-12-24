package fetch

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// The domains google.* and youtube.* that are Google's
// (components/google/core/common/google_tld_list.h).
const (
	googleTLDs  = "ac ad ae af ag al am as at aw az ba be bf bg bi bj bm bn bo bs bt by ca cat cc cd cf cg ch ci cl cm cn co co.ao co.bw co.ck co.cr co.gy co.hu co.id co.il co.im co.in co.je co.jp co.ke co.kr co.ls co.ma co.mz co.nz co.rs co.th co.tz co.ug co.uk co.uz co.ve co.vi co.za co.zm co.zw com com.af com.ag com.ai com.ar com.au com.bd com.bh com.bi com.bn com.bo com.br com.by com.bz com.cn com.co com.cu com.cy com.do com.dz com.ec com.eg com.er com.et com.fj com.ge com.gh com.gi com.gp com.gr com.gt com.gy com.hk com.ht com.iq com.jm com.jo com.kh com.kw com.kz com.lb com.lv com.ly com.mm com.mt com.mx com.my com.na com.nc com.nf com.ng com.ni com.np com.nr com.om com.pa com.pe com.pg com.ph com.pk com.pl com.pr com.ps com.pt com.py com.qa com.ru com.sa com.sb com.sg com.sl com.sv com.tj com.tm com.tn com.tr com.tw com.ua com.uy com.vc com.ve com.vn cv cz de dj dk dm do dz ec ee es eu fi fm fr ga gd ge gf gg gl gm gp gr gw gy hk hn hr ht hu ie im in info io iq is it it.ao je jo jobs jp kg ki km kr kz la li lk lt lu lv ma md me mg mh mk ml mn mr ms mu mv mw mx ne ne.jp net ng nl no nr nu off.ai org pf ph pk pl pn ps pt qa re ro rs ru rw sc se sg sh si sk sl sm sn so sr st sz td tel tg tk tl tm tn to tt tw ua us uz vg vn vu ws yt"
	youtubeTLDs = "ae al am at aw az ba be bg bh bo by ca cat ch cl co co.ae co.at co.cr co.hu co.id co.il co.in co.jp co.ke co.kr co.ma co.ni co.nz co.th co.tz co.ug co.uk co.ve co.za co.zw com com.ar com.au com.az com.bd com.bh com.bo com.br com.by com.co com.cy com.do com.ec com.ee com.eg com.es com.gh com.gr com.gt com.hk com.hn com.hr com.jm com.jo com.kw com.lb com.lv com.mk com.mt com.mx com.my com.ng com.ni com.om com.pa com.pe com.ph com.pk com.pt com.py com.qa com.ro com.sa com.sg com.sv com.tn com.tr com.tw com.ua com.uy com.ve cr cz de ec ee es fi fr ge gr gt hk hn hr hu ie in iq is it jo jp kr kz la li lk lt lv ma md me mk mn mx my ng ni nl pa pe ph pk pl pr pt qa ro rs ru sa se sg si sk sn soy sv tn ua ug uy vn"
)

var googleSuffixes = []string{".android.com", ".doubleclick.com", ".doubleclick.net", ".ggpht.com", ".googleadservices.com", ".googleapis.com",
	".googlesyndication.com", ".googleusercontent.com", ".googlevideo.com", ".gstatic.com", ".litepages.googlezip.net", ".youtubekids.com", ".ytimg.com"}

// ofGoogle is IsGoogleAssociatedDomainUrl of components/google/core/common/google_util.cc,
// for https.
func ofGoogle(u *url.URL) bool {
	if u == nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "googleweblight.com" || slices.ContainsFunc(googleSuffixes, func(s string) bool { return strings.HasSuffix(host, s) }) {
		return true
	}
	tlds := ""
	labels := strings.Split(host, ".")
	i := slices.IndexFunc(labels, func(l string) bool { return l == "google" || l == "youtube" })
	if i < 0 {
		return false
	}
	if tlds = googleTLDs; labels[i] == "youtube" {
		tlds = youtubeTLDs
	}
	tld := strings.Join(labels[i+1:], ".")
	if !slices.Contains(strings.Fields(tlds), tld) {
		return false
	}
	suffix, _ := publicsuffix.PublicSuffix(host)
	return suffix == tld
}

// tellSearchVersion has Google's sites know which version of Chromium's panel
// for searching with AI they talk to, as
// chrome/browser/contextual_tasks/contextual_tasks_url_loader_throttle.cc does:
// for pages, and for what pages of Google's load. A site that hears Gomium's
// own name isn't told.
func (f *Fetcher) tellSearchVersion(ctx context.Context, h http.Header, u *url.URL, page bool) {
	const name = "Chrome-Search-Capabilities-Version"
	h.Del(name)
	v := f.Mode().Get("request.search_capabilities")
	own, _ := ctx.Value(ownNameKey{}).(bool)
	if v == "" || v == "-" || own || f.wantsOwnName(u) || !ofGoogle(u) {
		return
	}
	if !page {
		if top, _, ok := TopLevel(ctx); !ok || !ofGoogle(top) {
			return
		}
	}
	h.Set(name, v)
}
