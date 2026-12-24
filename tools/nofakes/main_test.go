package nofakes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each snippet is a kind of fake hardware the scanner must catch, written
// to a temporary file (it's text here, not code in this package).
func TestScanCatchesFakes(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"regs_test.go":            "package x\ntype regs struct{}\nfunc (regs) Read32(off uint64) uint32 { return 0 }\nfunc (regs) Write32(off uint64, v uint32) {}\n",
		"disk_test.go":            "package x\ntype d struct{}\nfunc (d) BlockSize() int { return 512 }\nfunc (d) Blocks() uint64 { return 1 }\nfunc (d) ReadBlocks() error { return nil }\n",
		"named.go":                "package x\ntype FakeSSD struct{}\nfunc mockFirmware() {}\nvar dummyPHY int\n",
		"image_test.go":           "package x\nvar img = \"testdata/fat32.img.gz\"\n",
		"genimg_test.go":          "package x\nfunc TestGen() { _ = fat.Format(nil, 0, \"\"); _, _ = block.MakeGPT(0, 512, nil) }\n",
		"memdisk_test.go":         "package x\ntype memDisk []byte\nfunc (memDisk) ReadAt(p []byte, off int64) (int, error) { return 0, nil }\nfunc (memDisk) WriteAt(p []byte, off int64) (int, error) { return 0, nil }\n",
		"dart_test.go":            "package x\nfunc TestHandoff() { var f struct{ DARTLookup func() }; f.DARTLookup = func() {} }\n",
		"fs/btrfs_test.go":        "package btrfs\ntype sparseBuf struct{}\nfunc (*sparseBuf) ReadAt(p []byte, off int64) (int, error) { return 0, nil }\n",
		"tests/native/hw_test.go": "package native\nimport _ \"godeep/pkg/machw\"\nfunc TestHW() { _ = machw.StatusConfirmed; _ = \"docs/mac/hardware.db\" }\n",
		"lib_test.go":             "package x\nimport _ \"go.uber.org/mock/gomock\"\n",
		"realcode.go":             "package x\ntype Window struct{}\nfunc (Window) Read32(off uint64) uint32 { return 0 }\nfunc (Window) Write32(off uint64, v uint32) {}\n",
		"plainlogic_test.go":      "package x\nfunc TestAdd() {}\nfunc simple() {}\n",
	}
	var got []string
	for name, src := range cases {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(p, []byte(src), 0o644)
		for _, f := range scan(p) {
			got = append(got, name+" "+f.kind+" "+f.name)
		}
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"regs_test.go stands in for mmio.Regs regs",
		"disk_test.go stands in for block.Device d",
		"named.go fake by name FakeSSD",
		"named.go fake by name mockFirmware",
		"named.go fake by name dummyPHY",
		"image_test.go disk image as a stand-in disk",
		"genimg_test.go generated disk image as a stand-in disk fat.Format",
		"genimg_test.go generated disk image as a stand-in disk block.MakeGPT",
		"memdisk_test.go stands in for disk (io.ReaderAt+WriterAt) memDisk",
		"dart_test.go stands in for DART IOMMU address translation DARTLookup",
		"fs/btrfs_test.go stands in for disk (io.ReaderAt) sparseBuf",
		"tests/native/hw_test.go saved hardware status replayed as native test godeep/pkg/machw",
		"tests/native/hw_test.go saved hardware status replayed as native test StatusConfirmed",
		"tests/native/hw_test.go saved hardware status replayed as native test \"docs/mac/hardware.db\"",
		"lib_test.go mocking library go.uber.org/mock/gomock",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missed %q; found:\n%s", want, all)
		}
	}
	for _, bad := range []string{"realcode.go", "plainlogic_test.go"} {
		if strings.Contains(all, bad) {
			t.Errorf("false positive in %s:\n%s", bad, all)
		}
	}
}

// Web-technology drivers follow the same rule: no stand-in for the OAuth
// server, the network, the cookie store or the camera. Each snippet is
// text written to a temporary file, as above.
func TestScanCatchesWebFakes(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"oauth_test.go":     "package x\ntype fakeOAuth struct{}\nfunc mockFetch() {}\nvar stubMediaStream int\nvar fakeMediaCapture, dummyCookieJar int\ntype OIDCMock struct{}\n",
		"httpmock_test.go":  "package x\nimport _ \"github.com/jarcoal/httpmock\"\n",
		"gock_test.go":      "package x\nimport _ \"github.com/h2non/gock\"\n",
		"vcr_test.go":       "package x\nimport _ \"gopkg.in/dnaeon/go-vcr.v4/pkg/recorder\"\nimport _ \"github.com/dnaeon/go-vcr/recorder\"\n",
		"canned_test.go":    "package x\nimport \"net/http\"\ntype rt struct{}\nfunc (rt) RoundTrip(r *http.Request) (*http.Response, error) { return &http.Response{StatusCode: 200}, nil }\n",
		"jar_test.go":       "package x\ntype jar struct{}\nfunc (jar) SetCookies() {}\nfunc (jar) Cookies() {}\n",
		"camera_test.go":    "package x\ntype cam struct{}\nfunc (cam) EnumerateDevices() {}\nfunc (cam) StreamCamera() {}\nfunc (cam) StreamMicrophone() {}\n",
		"fakeidp_test.go":   "package x\nimport \"net/http/httptest\"\nfunc TestFakeIDP() { _ = httptest.NewServer; _ = \"/.well-known/openid-configuration\"; _ = \"/v1/messages\"; _ = \"_gh_sess\" }\n",
		"youtube_browse.go": "package x\nfunc renderYouTubeBrowsePage() string { return \"\" }\nfunc RenderBrowseHTML() string { return \"\" }\n",
		// A RoundTripper that wraps the real transport (tests/web's meter)
		// talks to the real server: not a fake.
		"wrapper_test.go": "package x\nimport \"net/http\"\ntype meter struct{ next http.RoundTripper }\nfunc (m *meter) RoundTrip(r *http.Request) (*http.Response, error) { return m.next.RoundTrip(r) }\n",
		// A real loopback server and a real jar in non-test code are fine.
		"realjar.go":        "package x\ntype Jar struct{}\nfunc (Jar) SetCookies() {}\nfunc (Jar) Cookies() {}\n",
		"realoauth_test.go": "package x\nfunc TestOAuthAuthCodePKCE() {}\nfunc simpleS256() {}\ntype provider struct{}\n",
	}
	var got []string
	for name, src := range cases {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, f := range scan(p) {
			got = append(got, name+" "+f.kind+" "+f.name)
		}
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"oauth_test.go fake by name fakeOAuth",
		"oauth_test.go fake by name mockFetch",
		"oauth_test.go fake by name stubMediaStream",
		"oauth_test.go fake by name fakeMediaCapture",
		"oauth_test.go fake by name dummyCookieJar",
		"oauth_test.go fake by name OIDCMock",
		"httpmock_test.go mocking library github.com/jarcoal/httpmock",
		"gock_test.go mocking library github.com/h2non/gock",
		"vcr_test.go mocking library gopkg.in/dnaeon/go-vcr.v4/pkg/recorder",
		"vcr_test.go mocking library github.com/dnaeon/go-vcr/recorder",
		"canned_test.go stands in for a web server (canned http.Response) rt",
		"jar_test.go stands in for http.CookieJar jar",
		"fakeidp_test.go stands in for an external service (httptest) \"/.well-known/openid-configuration\"",
		"fakeidp_test.go stands in for an external service (httptest) \"/v1/messages\"",
		"fakeidp_test.go stands in for an external service (httptest) \"_gh_sess\"",
		"camera_test.go stands in for content.MediaProvider cam",
		"youtube_browse.go site-specific fake HTML replacement youtube_browse.go",
		"youtube_browse.go site-specific fake HTML replacement renderYouTubeBrowsePage",
		"youtube_browse.go site-specific fake HTML replacement RenderBrowseHTML",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missed %q; found:\n%s", want, all)
		}
	}
	for _, bad := range []string{"wrapper_test.go", "realjar.go", "realoauth_test.go"} {
		if strings.Contains(all, bad) {
			t.Errorf("false positive in %s:\n%s", bad, all)
		}
	}
}
