package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func main() {
	dbPath := flag.String("db", filepath.FromSlash("docs/capability3d/godeep_capability_3d.sqlite"), "path to SQLite capability database")
	build := flag.Bool("build", false, "build or rebuild the SQLite capability database")
	exportHTML := flag.String("export-html", "", "write standalone WebGL (OpenGL ES) HTML fed from SQLite")
	exportSVG := flag.String("export-svg", "", "write 3D-projected SVG fed from SQLite")
	runGL := flag.Bool("gl", false, "launch native Windows OpenGL 3D viewer fed from SQLite")
	serveAddr := flag.String("serve", "", "serve live SQLite-fed WebGL app over HTTP (e.g. :8095)")
	summary := flag.Bool("summary", false, "print SQLite v_axis_summary and counts")
	flag.Parse()

	if *build {
		if err := BuildDatabase(*dbPath); err != nil {
			fmt.Fprintf(os.Stderr, "capability3d build error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("built SQLite capability DB: %s\n", filepath.ToSlash(*dbPath))
	} else {
		if _, err := os.Stat(*dbPath); os.IsNotExist(err) {
			if err := BuildDatabase(*dbPath); err != nil {
				fmt.Fprintf(os.Stderr, "capability3d auto-build error: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("initialized SQLite capability DB: %s\n", filepath.ToSlash(*dbPath))
		}
	}

	model, err := LoadFromSQLite(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "capability3d load error: %v\n", err)
		os.Exit(1)
	}

	if *summary || (!*build && *exportHTML == "" && *exportSVG == "" && !*runGL && *serveAddr == "") {
		printSummary(model)
	}

	if *exportHTML != "" {
		if err := os.MkdirAll(filepath.Dir(*exportHTML), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", filepath.Dir(*exportHTML), err)
			os.Exit(1)
		}
		page, err := RenderWebGLHTML(model)
		if err != nil {
			fmt.Fprintf(os.Stderr, "render WebGL HTML: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*exportHTML, []byte(page), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write HTML %s: %v\n", *exportHTML, err)
			os.Exit(1)
		}
		fmt.Printf("exported WebGL HTML: %s (%d bytes)\n", filepath.ToSlash(*exportHTML), len(page))
	}

	if *exportSVG != "" {
		if err := os.MkdirAll(filepath.Dir(*exportSVG), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", filepath.Dir(*exportSVG), err)
			os.Exit(1)
		}
		svg := RenderSVG(model)
		if err := os.WriteFile(*exportSVG, []byte(svg), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write SVG %s: %v\n", *exportSVG, err)
			os.Exit(1)
		}
		fmt.Printf("exported 3D SVG: %s (%d bytes)\n", filepath.ToSlash(*exportSVG), len(svg))
	}

	if *runGL {
		if err := RunOpenGLViewer(model); err != nil {
			fmt.Fprintf(os.Stderr, "OpenGL viewer error: %v\n", err)
			os.Exit(1)
		}
	}

	if *serveAddr != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := ServeHTTP(ctx, *serveAddr, *dbPath); err != nil {
			fmt.Fprintf(os.Stderr, "serve error: %v\n", err)
			os.Exit(1)
		}
	}
}

func printSummary(m *ModelData) {
	fmt.Printf("SQLite Database: %s (generated %s)\n", m.DatabasePath, m.GeneratedAt)
	fmt.Printf("Nodes: %d | Edges: %d | Excluded Insecure Protocols: %d\n",
		len(m.Milestones), len(m.Edges), len(m.ExcludedProtocols))
	fmt.Printf("Verified Frontier: X=%.1f%% Y=%.1f%% Z=%.1f%% | Built Horizon: X=%.1f%% Y=%.1f%% Z=%.1f%%\n",
		m.VerifiedFrontier.X, m.VerifiedFrontier.Y, m.VerifiedFrontier.Z,
		m.BuiltHorizon.X, m.BuiltHorizon.Y, m.BuiltHorizon.Z)
	for _, s := range m.Summaries {
		fmt.Printf("  %s-axis: %d total (%d verified, %d implemented, %d partial, %d planned) -> %.1f%% native / %.1f%% built\n",
			s.Axis, s.TotalCount, s.VerifiedCount, s.ImplementedCount, s.PartialCount, s.PlannedCount,
			s.VerifiedPct, s.BuiltPct)
	}
}
