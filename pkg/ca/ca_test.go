package ca

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"
	"time"
)

func TestTransactionAndAnimationSnapshot(t *testing.T) {
	root := NewLayer("root", image.Rect(0, 0, 1920, 1080))
	root.Color = color.RGBA{0x10, 0x10, 0x18, 0xff}
	tree := NewTree(root)

	child := NewLayer("panel", image.Rect(0, 0, 200, 100))
	child.Promotable = true
	t0 := time.Unix(1000, 0)

	v := tree.Commit(func(r *Layer) {
		r.AddSublayer(child)
		child.PosX = 100
		child.AddAnimation(Animation{
			Prop:     PropPosX,
			From:     0,
			To:       100,
			Start:    t0,
			Duration: 100 * time.Millisecond,
			Ease:     Linear,
		})
	})
	if v != 1 {
		t.Fatalf("version = %d, want 1", v)
	}

	// Mid-animation (50ms): presentation tree should be at X=50.
	snap, animating := tree.Snapshot(t0.Add(50 * time.Millisecond))
	if !animating {
		t.Fatal("expected animating=true at 50ms")
	}
	if len(snap.Children) != 1 {
		t.Fatalf("children = %d, want 1", len(snap.Children))
	}
	if got := snap.Children[0].Frame.Min.X; got != 50 {
		t.Errorf("mid-animation PosX = %d, want 50", got)
	}

	// Post-animation (120ms): presentation tree should reach X=100 and stop animating.
	snap2, animating2 := tree.Snapshot(t0.Add(120 * time.Millisecond))
	if animating2 {
		t.Fatal("expected animating=false at 120ms")
	}
	if got := snap2.Children[0].Frame.Min.X; got != 100 {
		t.Errorf("post-animation PosX = %d, want 100", got)
	}
	if math.Abs(snap2.Children[0].Opacity-1.0) > 1e-6 {
		t.Errorf("opacity = %v, want 1.0", snap2.Children[0].Opacity)
	}
}

func TestDisplayLinkCancel(t *testing.T) {
	vsync := make(chan time.Time, 4)
	dl := NewDisplayLink(vsync)

	ctx, cancel := context.WithCancel(context.Background())
	ticks := 0
	vsync <- time.Now()
	vsync <- time.Now()

	err := dl.Run(ctx, func(now time.Time) error {
		ticks++
		if ticks == 2 {
			cancel()
		}
		return nil
	})
	if err != context.Canceled {
		t.Fatalf("DisplayLink.Run = %v, want context.Canceled", err)
	}
	if ticks != 2 {
		t.Fatalf("ticks = %d, want 2", ticks)
	}
}
