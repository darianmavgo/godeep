package settings

import (
	"context"
	"testing"
	"time"

	"godeep/fs/memfs"
)

// A new database starts Wi-Fi, then Tailscale after it.
func TestStartupSeeded(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SeedDefaults(ctx); err != nil { // what the boot does
		t.Fatal(err)
	}
	all, err := s.StartupServices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waves, skipped := StartupOrder(all)
	if len(skipped) != 0 || len(waves) != 2 || len(waves[0]) != 1 || waves[0][0].Run != "wifi auto" ||
		len(waves[1]) != 1 || waves[1][0].Run != "tailscale auto" {
		t.Fatalf("seeded order: %+v skipped %v", waves, skipped)
	}
}

func TestStartupPutDelete(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.PutStartupService(ctx, StartupService{Name: "sync", Run: "echo hi", After: "tailscale", Delay: 1500 * time.Millisecond, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutStartupService(ctx, StartupService{Name: "loop", Run: "x", After: "loop"}); err == nil {
		t.Fatal("a service waiting for itself was accepted")
	}
	if err := s.DeleteStartupService(ctx, "wifi"); err != nil {
		t.Fatal(err)
	}
	all, _ := s.StartupServices(ctx)
	waves, skipped := StartupOrder(all)
	if len(waves) != 0 || skipped["tailscale"] == "" || skipped["sync"] == "" {
		t.Fatalf("without wifi: waves %+v skipped %v", waves, skipped)
	}
	for _, v := range all {
		if v.Name == "sync" && v.Delay != 1500*time.Millisecond {
			t.Fatalf("delay %v", v.Delay)
		}
	}
}

func TestStartupOrderLoop(t *testing.T) {
	waves, skipped := StartupOrder([]StartupService{
		{Name: "a", After: "b", Enabled: true}, {Name: "b", After: "a", Enabled: true},
		{Name: "c", Enabled: true}, {Name: "d", After: "c", Enabled: false},
	})
	if len(waves) != 1 || waves[0][0].Name != "c" || skipped["a"] == "" || skipped["b"] == "" {
		t.Fatalf("waves %+v skipped %v", waves, skipped)
	}
}
