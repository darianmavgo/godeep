package devtools

import "testing"

// The answers are those of Chromium 162.
func TestSiteInfo(t *testing.T) {
	c := connect(t, newTab(t, site(t, map[string]string{"/": "<title>One</title>"})+"/"))
	c.want("Storage.getTrustTokens", `{}`, `{"tokens":[]}`)
	c.want("Storage.clearTrustTokens", `{"issuerOrigin":"https://a.test/b"}`, `{"didDeleteTokens":false}`)
	c.want("Storage.clearTrustTokens", `{"issuerOrigin":"x"}`, `x is not a valid URL`)
	c.want("SystemInfo.getFeatureState", `{"featureState":"DIPS"}`, `{"featureEnabled":true}`)
	c.want("SystemInfo.getFeatureState", `{"featureState":"none"}`, `Unknown feature`)
	c.want("Network.enableReportingApi", `{"enable":true}`, `{}`)
	c.want("WebMCP.enable", `{}`, `{}`)
	c.want("Ads.getAdMetrics", `{}`, `{"metrics":{"averageViewportAdCount":0,"averageViewportAdDensityByArea":0,"removeAdFrames":[],"totalAdCpuTime":0,"totalAdNetworkBytes":0,"updateAdFrames":[],"viewportAdCount":0,"viewportAdDensityByArea":0}}`)
	c.want("Ads.getAdScripts", `{}`, `{"newScripts":[]}`)
	if answer, events := c.ask("Network.enableDeviceBoundSessions", `{"enable":true}`); answer != `{}` || events != `Network.deviceBoundSessionsAdded {"sessions":[]}` {
		t.Errorf("%s, %s", answer, events)
	}
	c.want("Network.enableDeviceBoundSessions", `{}`, `Invalid parameters`)
	c.want("Network.enableDeviceBoundSessions", `{"enable":false}`, `{}`)
	c.want("Network.deleteDeviceBoundSession", `{"key":{"site":"http://127.0.0.1","id":"x"}}`, `{}`)
	c.want("Network.deleteDeviceBoundSession", `{"key":{"site":"nonsense","id":"x"}}`, `Invalid site URL`)
	c.want("Network.deleteDeviceBoundSession", `{"key":{"site":"http://127.0.0.1"}}`, `Invalid parameters`)
	c.want("Page.getSpellCheckCustomDictionary", `{}`, `Invalid parameters`)
	c.want("Page.getSpellCheckCustomDictionary", `{"frameId":"`+c.s.FrameID()+`"}`, `{"words":[]}`)
	c.want("Page.setAdBlockingEnabled", `{"enabled":true}`, `Page domain is disabled.`)
	c.want("Page.enable", `{}`, `{}`)
	c.want("Page.setAdBlockingEnabled", `{"enabled":true}`, `{}`)
	for in, want := range map[string]string{
		"http://127.0.0.1:81": "http://127.0.0.1", "https://a.b.example.co.uk:8443": "https://example.co.uk", "x": "null", "file:///C:/a.html": "file://",
		"http://localhost:80": "http://localhost", "http://com": "http://com", "data:text/html,x": "null",
	} {
		c.want("Network.fetchSchemefulSite", `{"origin":"`+in+`"}`, `{"schemefulSite":"`+want+`"}`)
	}
}
