package block

import (
	"context"
	"testing"
)

func TestAnyOfPolicy(t *testing.T) {
	ctx := context.Background()
	efi := &Partition{Index: 4, Type: "EFI system"}
	basic := &Partition{Index: 5, Type: "basic data"}
	other := &Partition{Index: 7, Type: "Linux data"}

	allowEFI4 := func(_ context.Context, p *Partition) bool {
		return p.Type == "EFI system" && p.Index == 4
	}
	allowBasic5 := func(_ context.Context, p *Partition) bool {
		return p.Type == "basic data" && p.Index == 5
	}
	pol := AnyOf(nil, allowEFI4, allowBasic5)
	if !pol(ctx, efi) || !pol(ctx, basic) {
		t.Fatal("expected AnyOf to accept allowed partitions")
	}
	if pol(ctx, other) {
		t.Fatal("expected AnyOf to reject unrelated partition")
	}
	if EFISystemFAT32("BOOTGODEEP1")(ctx, other) {
		t.Fatal("expected EFISystemFAT32 to reject non-EFI partition without disk reads")
	}
}
