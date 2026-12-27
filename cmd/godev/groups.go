package godev

// helpGroups is the order `godev help` prints. A canonical target names one
// of these in targetGroup. Aliases are not listed here; they print on the
// canonical target's line.
var helpGroups = []struct{ id, title string }{
	{"build", "build"},
	{"mac", "Mac boot"},
	{"parallels", "Parallels"},
	{"apps", "apps"},
	{"watch", "watch"},
	{"check", "check"},
	{"data", "data"},
}

// targetGroup is the help section of each canonical target. add panics
// when a new target is missing, so help cannot grow a flat unsorted tail.
var targetGroup = map[string]string{
	"test": "build", "goroot.zip": "build", "kernel": "build", "image": "build",
	"hosted": "build", "everywhere64": "build", "logo": "build", "clean": "build",
	"toolchain-godeep": "build", "dmg": "build", "omarchy-pkg": "build",
	"gooutside-dist": "build", "debug-dist": "build", "godeep-native": "build",

	"goboot": "mac", "goboot-menu": "mac", "goboot-push": "mac", "goboot-stage1": "mac",
	"goboot-ref": "mac", "native": "mac", "deploy": "mac", "slots": "mac",
	"slot": "mac", "promote": "mac", "push": "mac", "hwloop": "mac",

	"efiboot": "parallels", "parallels-setup": "parallels", "parallels-data": "parallels",
	"parallels": "parallels", "parallels-open": "parallels", "ssh-parallels": "parallels",

	"linux": "apps", "linux-test": "apps", "linux-install": "apps", "linux-run": "apps",
	"macos": "apps", "macos-test": "apps", "macos-run": "apps", "macos-shots": "apps",
	"win11": "apps", "win11-install": "apps", "win11-run": "apps",
	"ios": "apps", "ios-xcframework": "apps", "ios-test": "apps",
	"hosted-run": "apps", "ssh": "apps", "clipd": "apps", "logrecv": "apps",
	"gooutside": "apps", "gooutside-view": "apps", "gooutside-demo": "apps",

	"parallels-hot": "watch", "hosted-hot": "watch",
	"linux-hot": "watch", "macos-hot": "watch", "win11-hot": "watch",
	"gooutside-hot": "watch", "logrecv-hot": "watch", "launch": "watch", "stop": "watch",
	"fleet": "watch",

	"check": "check", "check-parallels": "check", "check-omarchy": "check",
	"check-native": "check", "check-native-link": "check", "check-focus": "check", "check-web": "check", "check-signin": "check", "check-login": "check",
	"webref":  "check",
	"livecmp": "check",
	"livenet": "check",

	"firmware": "data", "firmware-wifi": "data", "firmware-bt": "data",
	"toolchain-sync": "data", "toolchain-push": "data", "vars": "data", "config": "data", "progress": "data",
	"hardware": "data", "secrets": "data", "agy-setup": "data", "sync-cookies": "data", "web-account-pull": "data", "keys": "data", "hooks": "data",
	"omarchy-ref": "data", "omarchy-kit": "data", "devicetree": "data", "lease": "data",
}
