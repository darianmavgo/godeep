package sh

import (
	"bytes"
	"context"
	"io/fs"
	"net/netip"
	"strings"
	"testing"

	"godeep/drivers/broadcom/brcmfmac"
	"godeep/fs/memfs"
	"godeep/kernel/vfs"
	"godeep/net/bluetooth"
	"godeep/pkg/settings"
)

func settingsEnv(t *testing.T) (Env, *memfs.FS, *bytes.Buffer) {
	t.Helper()
	ctx := context.Background()
	data := memfs.New("GODEEPDATA")
	ns := vfs.New(ctx, nil)
	ns.Mount("GODEEPDATA", data)
	var out bytes.Buffer
	return Env{FS: ns, Out: &out}, data, &out
}

// The JSON files from before the settings database are imported once and
// renamed; later saves go to the database only.
func TestWifiSettingsImport(t *testing.T) {
	ctx := context.Background()
	env, data, out := settingsEnv(t)
	data.Mkdir("godeep")
	data.Mkdir("godeep/wifi")
	data.WriteFile(legacyNetworks, []byte(`{"networks":[{"ssid":"home","passphrase":"correct horse"}]}`))
	ns, err := loadNetworks(ctx, env)
	if err != nil || len(ns) != 1 || ns[0].SSID != "home" || ns[0].Passphrase != "correct horse" {
		t.Fatalf("import: %+v, %v", ns, err)
	}
	if _, err := fs.Stat(data, legacyNetworks); err == nil {
		t.Fatal("the JSON file is still there after the import")
	}
	if _, err := fs.Stat(data, legacyNetworks+".imported"); err != nil {
		t.Fatal("no .imported copy")
	}
	if err := wifiCmd(ctx, env, nil, []string{"save", "cafe", "battery staple"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "saved cafe") {
		t.Fatalf("output: %q", out)
	}
	ns, err = loadNetworks(ctx, env)
	if err != nil || len(ns) != 2 || ns[0].SSID != "cafe" || ns[1].SSID != "home" {
		t.Fatalf("after save: %+v, %v", ns, err)
	}
	if err := wifiCmd(ctx, env, nil, []string{"save", "x", "short"}); err == nil {
		t.Fatal("a 5-character WPA2 passphrase was saved")
	}
}

func TestBondSettings(t *testing.T) {
	ctx := context.Background()
	env, data, _ := settingsEnv(t)
	data.Mkdir("godeep")
	data.Mkdir("godeep/bt")
	old := bluetooth.Bond{Addr: "D9:DB:FC:07:93:16", AddrType: "random", Name: "MX Master 3S", LTK: "0f0e0d0c0b0a09080706050403020100", SC: true}
	j, _ := bluetooth.EncodeBonds([]bluetooth.Bond{old})
	data.WriteFile(legacyBonds, j)
	vol, _ := godeepData(ctx, env)
	s := settingsBonds{vol: vol}
	bs, err := s.Load(ctx)
	if err != nil || len(bs) != 1 || bs[0].Name != "MX Master 3S" || bs[0].LTK != old.LTK {
		t.Fatalf("import: %+v, %v", bs, err)
	}
	kb := bluetooth.Bond{Addr: "04:4B:ED:00:11:22", AddrType: "bredr", Name: "Magic Keyboard", LinkKey: "00112233445566778899aabbccddeeff", KeyType: 5}
	if err := s.Save(ctx, []bluetooth.Bond{bs[0], kb}); err != nil {
		t.Fatal(err)
	}
	// forgetting everything stays forgotten: the JSON file doesn't come back
	if err := s.Save(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if bs, err := s.Load(ctx); err != nil || len(bs) != 0 {
		t.Fatalf("after forgetting all: %+v, %v", bs, err)
	}
	if err := s.Save(ctx, []bluetooth.Bond{kb}); err != nil {
		t.Fatal(err)
	}
	items, err := settings.Open(vol).List(ctx, settings.BluetoothBonds)
	if err != nil || len(items) != 1 || items[0].Key != kb.Addr || !strings.Contains(string(items[0].Value), `"link_key"`) {
		t.Fatalf("rows: %+v, %v", items, err)
	}
	if s != (settingsBonds{vol: vol}) {
		t.Fatal("two stores on one volume aren't equal: UseStore would reload")
	}
}

// settings shows and changes godeep.db; setenv's variables reach every
// new shell, in both the POSIX runner and godeep's own.
func TestSettingsCmd(t *testing.T) {
	ctx := context.Background()
	env, data, out := settingsEnv(t)
	env.Sh = NewState()
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := settingsCmd(ctx, env, nil, args); err != nil {
			t.Fatalf("settings %v: %v", args, err)
		}
		return out.String()
	}
	if s := run(); !strings.Contains(s, "GODEEPDATA:godeep/godeep.db (SQLite)") || !strings.Contains(s, "empty") {
		t.Fatalf("overview: %q", s)
	}
	run("set", "pkg.godeep/apps/foo", "prefs", `{"dark":true}`)
	run("set", "pkg.godeep/apps/foo", "greeting", "hello", "world")
	if s := run("get", "pkg.godeep/apps/foo", "greeting"); s != "\"hello world\"\n" {
		t.Fatalf("get: %q", s)
	}
	if err := setenvCmd(ctx, env, nil, []string{"EDITOR", "micro"}); err != nil {
		t.Fatal(err)
	}
	data.WriteFile("rc.txt", []byte("echo rc:$EDITOR\n"))
	run("put", "rc", "GODEEPDATA:rc.txt")
	if s := run("cat", "rc"); s != "echo rc:$EDITOR\n" {
		t.Fatalf("cat: %q", s)
	}
	s := run()
	for _, w := range []string{"pkg.godeep/apps/foo", "package godeep/apps/foo", "env", "config.files", "wifi_networks"} {
		if !strings.Contains(s, w) {
			t.Fatalf("overview lacks %q: %q", w, s)
		}
	}
	if s := run("sql", "SELECT", "package,", "key", "FROM", "packages", "ORDER", "BY", "key"); !strings.Contains(s, "godeep/apps/foo  greeting") {
		t.Fatalf("sql: %q", s)
	}
	if err := settingsCmd(ctx, env, nil, []string{"sql", "DELETE FROM settings"}); err == nil {
		t.Fatal("settings sql without -w changed the database")
	}
	run("rm", "pkg.godeep/apps/foo", "prefs")
	if err := settingsCmd(ctx, env, nil, []string{"get", "pkg.godeep/apps/foo", "prefs"}); err == nil {
		t.Fatal("rm didn't")
	}

	// a new shell starts with EDITOR, in both runners
	env2 := env
	env2.Sh = NewState()
	if err := loadSavedEnv(ctx, env2); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runLine(ctx, env2, nil, "echo $EDITOR"); err != nil || out.String() != "micro\n" {
		t.Fatalf("POSIX runner: %q %v", out, err)
	}
	out.Reset()
	if err := source(ctx, env2, nil, []string{"settings:rc"}); err != nil || out.String() != "rc:micro\n" {
		t.Fatalf("source settings:rc: %q %v", out, err)
	}
	// setenv -u forgets it, here and in later shells
	if err := setenvCmd(ctx, env2, nil, []string{"-u", "EDITOR"}); err != nil {
		t.Fatal(err)
	}
	env3 := env
	env3.Sh = NewState()
	loadSavedEnv(ctx, env3)
	if env3.Sh.lookup("EDITOR") != "" || env2.Sh.lookup("EDITOR") != "" {
		t.Fatal("setenv -u didn't forget")
	}
}

func TestSettingsImportDocument(t *testing.T) {
	ctx := context.Background()
	env, data, out := settingsEnv(t)
	yaml := []byte("editor: micro\ntheme: dark\nservers:\n  - name: a\n    port: 1\n")
	if err := data.WriteFile("app.yaml", yaml); err != nil {
		t.Fatal(err)
	}
	if err := settingsCmd(ctx, env, nil, []string{"put", "app.yaml", "GODEEPDATA:app.yaml"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(data, "app.yaml"); err != nil {
		t.Fatal("put removed the file")
	}
	out.Reset()
	if err := settingsCmd(ctx, env, nil, []string{"sql", "SELECT", "editor", "FROM", "doc_app"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "micro") {
		t.Fatalf("put sql: %q", out)
	}
	toml := []byte("editor = \"vim\"\ntheme = \"dim\"\n\n[[servers]]\nname = \"z\"\nport = 9\n")
	if err := data.WriteFile("other.toml", toml); err != nil {
		t.Fatal(err)
	}
	if err := settingsCmd(ctx, env, nil, []string{"import", "GODEEPDATA:other.toml"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(data, "other.toml"); err != nil {
		t.Fatal("import renamed the file")
	}
	out.Reset()
	if err := settingsCmd(ctx, env, nil, []string{"cat", "other.toml"}); err != nil || out.String() != string(toml) {
		t.Fatalf("cat: %q %v", out, err)
	}
}

func TestFreshAddr(t *testing.T) {
	gadget := netip.MustParsePrefix("169.254.15.15/16")
	lan := netip.MustParsePrefix("192.168.4.44/22")
	if _, ok := freshAddr(gadget, gadget); ok {
		t.Fatal("the address already configured is not the Wi-Fi lease")
	}
	if got, ok := freshAddr(gadget, lan); !ok || got != lan.String() {
		t.Fatalf("new lease: %q %v", got, ok)
	}
	if got, ok := freshAddr(netip.Prefix{}, lan); !ok || got != lan.String() {
		t.Fatalf("first address: %q %v", got, ok)
	}
	if _, ok := freshAddr(netip.Prefix{}, netip.Prefix{}); ok {
		t.Fatal("no address")
	}
}

// wifi auto's last line names the saved network and where it came from,
// connected or not (here: no radio on the host).
func TestWifiAutoBanner(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	err := wifiCmd(ctx, env, nil, []string{"auto"})
	if err == nil || !strings.Contains(out.String(), "==> Wi-Fi: NOT connected: no saved networks") {
		t.Fatalf("empty: %q %v", out, err)
	}
	if err := wifiCmd(ctx, env, nil, []string{"save", "patrick-eero", "correct horse"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = wifiCmd(ctx, env, nil, []string{"auto"})
	want := "==> Wi-Fi: NOT connected to patrick-eero (saved in GODEEPDATA:godeep/godeep.db, table wifi_networks): no radio"
	if err == nil || !strings.Contains(out.String(), want) {
		t.Fatalf("got %q %v\nwant %q", out, err, want)
	}
}

// wifi import merges another settings database (a volume's godeep.db or a
// carried .db file) into GODEEPDATA's; same SSID: the imported one wins.
func TestWifiImport(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	usb := memfs.New("USB")
	env.FS.Mount("USB", usb)
	if err := wifiCmd(ctx, env, nil, []string{"save", "home", "old passphrase"}); err != nil {
		t.Fatal(err)
	}
	carried := settings.OpenFile(usb, "wifi.db")
	if err := carried.PutAll(ctx, settings.WiFiNetworks, map[string]any{
		"home": brcmfmac.Network{SSID: "home", Passphrase: "new passphrase"},
		"cafe": brcmfmac.Network{SSID: "cafe"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wifiCmd(ctx, env, nil, []string{"import", "USB:wifi.db"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "imported cafe, home from USB:wifi.db into GODEEPDATA:godeep/godeep.db") {
		t.Fatalf("output: %q", out)
	}
	ns, err := loadNetworks(ctx, env)
	if err != nil || len(ns) != 2 || ns[0].SSID != "cafe" || ns[1].Passphrase != "new passphrase" {
		t.Fatalf("after import: %+v, %v", ns, err)
	}
	// a volume name means its godeep.db
	if err := settings.Open(usb).Put(ctx, settings.WiFiNetworks, "lab", brcmfmac.Network{SSID: "lab", Passphrase: "12345678"}); err != nil {
		t.Fatal(err)
	}
	if err := wifiCmd(ctx, env, nil, []string{"import", "USB"}); err != nil {
		t.Fatal(err)
	}
	if ns, _ := loadNetworks(ctx, env); len(ns) != 3 {
		t.Fatalf("after importing USB's godeep.db: %+v", ns)
	}
	for _, bad := range [][]string{{"import", "GODEEPDATA"}, {"import", "USB:none.db"}, {"import"}} {
		if err := wifiCmd(ctx, env, nil, bad); err == nil {
			t.Errorf("wifi %v: no error", bad)
		}
	}
	// a bad network in the source stops the import before anything is written
	settings.OpenFile(usb, "bad.db").Put(ctx, settings.WiFiNetworks, "x", brcmfmac.Network{SSID: "x", Passphrase: "short"})
	if err := wifiCmd(ctx, env, nil, []string{"import", "USB:bad.db"}); err == nil {
		t.Error("a 5-character passphrase was imported")
	}
	// godeep native has no host Wi-Fi to export
	if err := wifiCmd(ctx, env, nil, []string{"export"}); err == nil || !strings.Contains(err.Error(), "godeep-hosted on Linux") {
		t.Errorf("export without HostWiFi: %v", err)
	}
}

// bt export needs no controller; without the host's BlueZ it says why.
func TestBtExportNoHost(t *testing.T) {
	env, _, _ := settingsEnv(t)
	for _, cmd := range []string{"bt", "bluetooth"} {
		err := runBuiltin(t, env, cmd, "export")
		if err == nil || !strings.Contains(err.Error(), "godeep-hosted on Linux") {
			t.Errorf("%s export without HostBluetooth: %v", cmd, err)
		}
	}
}

func runBuiltin(t *testing.T, env Env, name string, args ...string) error {
	t.Helper()
	b, ok := builtins[name]
	if !ok {
		t.Fatalf("no builtin %s", name)
	}
	return b.run(context.Background(), env, nil, args)
}

// settings -for and setenv -for keep a value for one platform; every
// other platform reads the shared one (pkg/settings target.go).
func TestSettingsForTarget(t *testing.T) {
	ctx := context.Background()
	env, data, out := settingsEnv(t)
	if err := setenvCmd(ctx, env, nil, []string{"EDITOR", "vi"}); err != nil {
		t.Fatal(err)
	}
	if err := setenvCmd(ctx, env, nil, []string{"-for", "plan9/386", "EDITOR", "acme"}); err != nil {
		t.Fatal(err)
	}
	if err := settingsCmd(ctx, env, nil, []string{"-for", "plan9", "set", "env", "SHELL", "rc"}); err != nil {
		t.Fatal(err)
	}
	st := settings.Open(data)
	plan9, _ := st.As(settings.Target{GOOS: "plan9", GOARCH: "386"}).Env(ctx)
	here, _ := st.Env(ctx)
	if plan9["EDITOR"] != "acme" || plan9["SHELL"] != "rc" || here["EDITOR"] != "vi" || here["SHELL"] != "" {
		t.Fatalf("plan9 %v, here %v", plan9, here)
	}
	out.Reset()
	if err := settingsCmd(ctx, env, nil, []string{"targets", "env"}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "plan9/386") || !strings.Contains(s, "(all)") {
		t.Fatalf("targets:\n%s", s)
	}
	out.Reset()
	if err := settingsCmd(ctx, env, nil, []string{"-for", "plan9/386", "get", "env", "EDITOR"}); err != nil || strings.TrimSpace(out.String()) != `"acme"` {
		t.Fatalf("get -for: %q %v", out, err)
	}
	if err := setenvCmd(ctx, env, nil, []string{"-for", "plan9/386", "-u", "EDITOR"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.As(settings.Target{GOOS: "plan9", GOARCH: "386"}).Env(ctx); p["EDITOR"] != "vi" {
		t.Fatalf("after -u, plan9 reads %q", p["EDITOR"])
	}
	if err := settingsCmd(ctx, env, nil, []string{"-for", "bad target!", "get", "env", "X"}); err == nil {
		t.Fatal("bad target accepted")
	}
}

func TestSettingsHidePrivateKey(t *testing.T) {
	env, data, out := settingsEnv(t)
	if err := settings.Open(data).Put(t.Context(), settings.GoShareConfig, "identity", map[string]string{"pub": "aa", "priv": "topsecret"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"ls", settings.GoShareConfig}, {"get", settings.GoShareConfig, "identity"}, {"targets", settings.GoShareConfig}, {"sql", "SELECT * FROM goshare_config"}} {
		out.Reset()
		if err := settingsCmd(t.Context(), env, nil, args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if strings.Contains(out.String(), "topsecret") {
			t.Errorf("%v shows the private key", args)
		}
	}
}
