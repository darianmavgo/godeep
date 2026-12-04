package kernel

import (
	"bytes"
	"context"
	"io/fs"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// godeep.conf and rc dropped on GODEEPDATA go into godeep.db (replacing
// the stored ones) and are read from there; the files are renamed.
func TestConfigFilesInDB(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	vol.Mkdir("godeep")
	vol.WriteFile(confFile, []byte("ntp = off\n"))
	vol.WriteFile(rcFile, []byte("wifi auto\n"))
	var log bytes.Buffer
	conf, rc, from := configFiles(ctx, vol, &log)
	if string(conf) != "ntp = off\n" || string(rc) != "wifi auto\n" || from != "GODEEPDATA:godeep/godeep.db" {
		t.Fatalf("%q %q %q\n%s", conf, rc, from, log.String())
	}
	if _, err := fs.Stat(vol, confFile); err == nil {
		t.Fatal("godeep.conf not renamed")
	}
	// the next boot reads the database; a new file replaces the stored conf
	vol.WriteFile(confFile, []byte("ntp = time.apple.com\n"))
	conf, rc, _ = configFiles(ctx, vol, &log)
	if string(conf) != "ntp = time.apple.com\n" || string(rc) != "wifi auto\n" {
		t.Fatalf("second boot: %q %q", conf, rc)
	}
	// rc removed with `settings rm config.files rc`: none
	settings.Open(vol).RemoveConfig(ctx, rcName)
	if _, rc, _ = configFiles(ctx, vol, &log); rc != nil {
		t.Fatalf("removed rc: %q", rc)
	}
}
