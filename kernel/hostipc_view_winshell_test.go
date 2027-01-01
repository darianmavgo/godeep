package kernel

import (
	"strings"
	"testing"

	"github.com/darianmavgo/hostui/uiview"
)

func TestWinShellViewsRenderAllFormats(t *testing.T) {
	cases := []struct {
		name string
		exec map[string]uiview.Executer
		data any
		want []string
	}{
		{
			name: "launcher",
			exec: launcherTemplates(),
			data: launcherViewData{
				Query: "2+2",
				Note:  "ready",
				Hits:  []launcherHitRow{{Idx: 0, Kind: "calc", Title: "= 4", Subtitle: "Calculator"}},
			},
			want: []string{"launcher_query", "hit_0"},
		},
		{
			name: "bar",
			exec: barTemplates(),
			data: barViewData{
				Windows:      []barWinItem{{Idx: 0, Label: "Editor", Foreground: true}},
				AudioText:    "50%",
				PerfText:     "RAM 42%",
				ClockText:    "20:30",
				TryActive:    true,
				TryRemaining: "14m59s",
			},
			want: []string{"bar_launcher", "bar_tile", "bar_restore", "win_0"},
		},
		{
			name: "cliphist",
			exec: cliphistTemplates(),
			data: cliphistViewData{
				Query:  "",
				Note:   "synced",
				Items:  []clipItemRow{{ID: 1, Preview: "hello world", Meta: "12:00:00"}},
				Emojis: []emojiRow{{Idx: 0, Char: "🚀", Name: "rocket"}},
			},
			want: []string{"clip_query", "clip_copy_1"},
		},
		{
			name: "quick",
			exec: quickTemplates(),
			data: quickViewData{
				AudioVolume:    65,
				AudioMuted:     false,
				NightLightOn:   true,
				QuietMinimized: true,
				TryActive:      false,
				PerfSummary:    "RAM 40%",
				Note:           "ok",
			},
			want: []string{"q_vol_down", "q_mute", "q_nightlight", "q_eco", "q_tile"},
		},
		{
			name: "winshell",
			exec: winshellTemplates(),
			data: winShellViewData{
				Tab:            "dashboard",
				IsDash:         true,
				Note:           "ready",
				RAMText:        "40% (16000 MB free)",
				AudioText:      "50%",
				MonitorText:    "1 monitors · 3 windows",
				FullscreenText: "none",
				TryStatusText:  "Inactive",
				EdgeTop:        true,
			},
			want: []string{"ws_try_15", "ws_try_stop", "ws_tile_dwindle"},
		},
	}

	for _, tc := range cases {
		v := &uiview.View{Name: tc.name, Templates: tc.exec}
		for _, format := range []string{"xaml", "qml", "swiftui"} {
			markup, tree, err := v.Render(format, tc.data)
			if err != nil {
				t.Fatalf("%s (%s): render failed: %v\n%s", tc.name, format, err, markup)
			}
			ids := "," + strings.Join(tree.IDs(), ",") + ","
			for _, id := range tc.want {
				// winshell.xaml shows ws_tile_dwindle on the tiling tab, whereas qml/swiftui show it at top level.
				if tc.name == "winshell" && format == "xaml" && id == "ws_tile_dwindle" {
					continue
				}
				if !strings.Contains(ids, ","+id+",") {
					t.Errorf("%s (%s): missing expected id %q in %s", tc.name, format, id, ids)
				}
			}
		}
	}
}
