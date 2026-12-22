package kernel

import (
	"context"
	"fmt"
	"sync"
	"time"

	"godeep/pkg/hostipc"
	"godeep/pkg/uiview"
	"godeep/pkg/web/content"
	"godeep/pkg/web/paint"
)

type gofarViewData struct {
	URL        string
	Title      string
	Status     string
	CanBack    bool
	CanForward bool
}

type devtoolsConsoleItem struct {
	Text string
}

type devtoolsNetworkItem struct {
	Method string
	URL    string
	Status string
}

type devtoolsViewData struct {
	Console []devtoolsConsoleItem
	Network []devtoolsNetworkItem
}

var webDemoState = struct {
	mu      sync.Mutex
	url     string
	title   string
	status  string
	console []devtoolsConsoleItem
	network []devtoolsNetworkItem
	surface *hostipc.ViewportSurface
	notice  hostipc.FrameNotice
}{
	url:   "godeep://showcase",
	title: "GoDeep Unified Web Engine (Blink + QuickJS + Wasm + WebRTC)",
}

const bootShowcaseHTML = `<!DOCTYPE html>
<html>
<head>
<title>GoDeep Unified Web Engine</title>
<style>
  body {
    margin: 0;
    padding: 24px;
    font-family: sans-serif;
    background: oklch(0.18 0.03 255);
    color: oklch(0.95 0.01 255);
  }
  .card {
    display: inline-flex;
    flex-direction: column;
    gap: 12px;
    padding: 20px;
    width: calc(100% - 48px);
    border-radius: 12px;
    background: oklch(0.24 0.04 255);
  }
  .badge {
    display: inline-flex;
    padding: 4px 10px;
    border-radius: 6px;
    background: oklch(0.62 0.18 150);
    color: #0b1220;
    font-weight: bold;
  }
</style>
</head>
<body>
  <div class="card">
    <div class="badge" id="status">Booting...</div>
    <h1>GoDeep + ChromiumGo Unified Stack</h1>
    <p id="info">Blink DOM/CSS/Layout + QuickJS ES2023 + wazero Wasm + WebRTC + ViewportSurface</p>
    <svg width="120" height="24" viewBox="0 0 120 24">
      <rect x="2" y="2" width="116" height="20" rx="4" fill="none" stroke="#38bdf8" stroke-width="2"/>
    </svg>
  </div>
  <script>
    const el = document.getElementById("status");
    if (el) { el.textContent = "QuickJS ES2023 + oklch() + calc() + inline-flex + SVG Ready"; }
    console.log("GoDeep boot showcase rendered via pkg/web/content");
  </script>
</body>
</html>`

// RunWebShowcase renders the unified ChromiumGo/GoDeep boot showcase page
// using pkg/web/content (Blink + QuickJS) and blits it to a ViewportSurface.
func RunWebShowcase(ctx context.Context) (hostipc.FrameNotice, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	page, err := content.LoadHTMLWithOptions(ctx, "godeep://showcase", bootShowcaseHTML, content.Options{
		ViewportWidth:       800,
		ViewportHeight:      480,
		SkipExternalScripts: true,
	})
	if err != nil {
		return hostipc.FrameNotice{}, err
	}
	img := paint.Paint(page.Layout(800), 800)

	webDemoState.mu.Lock()
	defer webDemoState.mu.Unlock()

	if webDemoState.surface == nil {
		surf, err := hostipc.NewViewportSurface("gofar-boot", "")
		if err != nil {
			return hostipc.FrameNotice{}, err
		}
		webDemoState.surface = surf
	}

	var notice hostipc.FrameNotice
	if img != nil {
		b := img.Bounds()
		notice, err = webDemoState.surface.WriteFrame(img.Pix, b.Dx(), b.Dy(), 1.0, hostipc.DirtyRect{})
		if err != nil {
			return hostipc.FrameNotice{}, err
		}
		webDemoState.notice = notice
	}
	webDemoState.status = fmt.Sprintf("DONE: Rendered %dx%d RGBA8 frame #%d (%d scripts, %d warnings) -> %s", notice.Width, notice.Height, notice.Seq, page.ScriptsRun, len(page.Warnings), notice.Path)
	webDemoState.console = []devtoolsConsoleItem{{Text: "GoDeep boot showcase rendered via pkg/web/content"}}
	webDemoState.network = []devtoolsNetworkItem{{Method: "GET", URL: "godeep://showcase", Status: "200 OK"}}
	fmt.Printf("[gofar-boot] %s\n", webDemoState.status)
	return notice, nil
}

func (s *hostIPCService) gofarView() *uiview.View {
	return &uiview.View{
		Name:      "gofar",
		Templates: viewTemplates("gofar"),
		Data: func(ctx context.Context) (any, error) {
			webDemoState.mu.Lock()
			if webDemoState.status == "" {
				webDemoState.mu.Unlock()
				_, _ = RunWebShowcase(ctx)
				webDemoState.mu.Lock()
			}
			defer webDemoState.mu.Unlock()
			return gofarViewData{
				URL:    webDemoState.url,
				Title:  webDemoState.title,
				Status: webDemoState.status,
			}, nil
		},
	}
}

func (s *hostIPCService) devtoolsView() *uiview.View {
	return &uiview.View{
		Name:      "devtools",
		Templates: viewTemplates("devtools"),
		Data: func(ctx context.Context) (any, error) {
			webDemoState.mu.Lock()
			defer webDemoState.mu.Unlock()
			return devtoolsViewData{
				Console: append([]devtoolsConsoleItem(nil), webDemoState.console...),
				Network: append([]devtoolsNetworkItem(nil), webDemoState.network...),
			}, nil
		},
	}
}
