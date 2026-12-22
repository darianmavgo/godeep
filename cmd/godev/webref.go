package godev

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"godeep/tools/webref"
)

func init() {
	addArgs("webref", "differential web oracle vs real Chrome: webref diff|boxdiff|pixdiff|netdiff URL [--width 1280] [--height 720] [--threshold 2] [--settle 800ms] [--out DIR] [--json]; webref authcheck [google|github|all] [--email test@gmail.com] [--user testuser] [--out bin/webref/authcheck] [--wait 15s] [--headful] [--no-chrome] [--via-go] [--ua chrome|chromium|STRING] [--json]", webrefCmd)
}

type webrefFlags struct {
	sub       string
	url       string
	width     int
	height    int
	threshold float64
	settle    time.Duration
	outDir    string
	asJSON    bool
}

func parseWebrefArgs(args []string) (webrefFlags, error) {
	f := webrefFlags{
		width:     1280,
		height:    720,
		threshold: 2.0,
		settle:    800 * time.Millisecond,
		outDir:    "bin/webref/latest",
	}
	if len(args) == 0 {
		return f, errors.New("usage: godev webref diff|boxdiff|pixdiff|netdiff URL [--width 1280] [--height 720] [--threshold 2] [--settle 800ms] [--out DIR] [--json]")
	}
	f.sub, args = args[0], args[1:]
	switch f.sub {
	case "diff", "boxdiff", "pixdiff", "netdiff":
	default:
		return f, fmt.Errorf("webref: unknown subcommand %q (want diff, boxdiff, pixdiff, netdiff, authcheck)", f.sub)
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			if f.url == "" {
				f.url = a
				continue
			}
			return f, fmt.Errorf("webref: unexpected argument %q", a)
		}
		trimmed := strings.TrimPrefix(a, "--")
		if trimmed == "json" {
			f.asJSON = true
			continue
		}
		name, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			if i+1 >= len(args) {
				return f, fmt.Errorf("webref: %s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "width":
			n, err := strconv.Atoi(val)
			if err != nil || n < 100 {
				return f, fmt.Errorf("webref: invalid --width %q", val)
			}
			f.width = n
		case "height":
			n, err := strconv.Atoi(val)
			if err != nil || n < 100 {
				return f, fmt.Errorf("webref: invalid --height %q", val)
			}
			f.height = n
		case "threshold":
			v, err := strconv.ParseFloat(val, 64)
			if err != nil || v <= 0 {
				return f, fmt.Errorf("webref: invalid --threshold %q", val)
			}
			f.threshold = v
		case "settle":
			d, err := time.ParseDuration(val)
			if err != nil || d <= 0 {
				return f, fmt.Errorf("webref: invalid --settle %q", val)
			}
			f.settle = d
		case "out":
			f.outDir = val
		case "json":
			f.asJSON = val != "false" && val != "0"
		default:
			return f, fmt.Errorf("webref: unknown flag --%s", name)
		}
	}
	if f.url == "" {
		return f, fmt.Errorf("webref %s: URL is required", f.sub)
	}
	return f, nil
}

func webrefCmd(r *Run, args []string) error {
	if len(args) > 0 && args[0] == "authcheck" {
		return webrefAuthCheckCmd(r, args[1:])
	}
	f, err := parseWebrefArgs(args)
	if err != nil {
		return err
	}

	chromeCap, err := webref.CaptureChrome(r.ctx, "", f.url, f.width, f.height, f.settle)
	if err != nil {
		return err
	}
	pureCap, err := webref.CapturePureGoWithOptions(r.ctx, f.url, f.width, f.height, f.settle, webref.PureGoOptions{
		DarkMode: chromeCap.DarkMode,
	})
	if err != nil {
		return err
	}

	type combinedReport struct {
		URL       string                `json:"url"`
		Viewport  string                `json:"viewport"`
		NetDeltas []webref.NetDelta     `json:"net_deltas,omitempty"`
		BoxDeltas []webref.BoxDelta     `json:"box_deltas,omitempty"`
		PixReport *webref.PixDiffReport `json:"pix_report,omitempty"`
		OutDir    string                `json:"out_dir,omitempty"`
	}

	rep := combinedReport{
		URL:      f.url,
		Viewport: fmt.Sprintf("%dx%d", f.width, f.height),
	}

	if f.sub == "netdiff" || f.sub == "diff" {
		rep.NetDeltas = webref.DiffNet(chromeCap.Net, pureCap.Net)
	}
	if f.sub == "boxdiff" || f.sub == "diff" {
		rep.BoxDeltas = webref.DiffBoxes(chromeCap.Boxes, pureCap.Boxes, f.threshold)
	}
	if f.sub == "pixdiff" || f.sub == "diff" {
		pixRep, heatmap, err := webref.DiffImages(chromeCap.Image, pureCap.Image, webref.FlattenDOMBoxes(chromeCap.Boxes))
		if err != nil {
			return err
		}
		rep.PixReport = pixRep
		outDir := r.Path(f.outDir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return err
		}
		if err := writePNGFile(filepath.Join(outDir, "chrome.png"), chromeCap.Image); err != nil {
			return err
		}
		if err := writePNGFile(filepath.Join(outDir, "purego.png"), pureCap.Image); err != nil {
			return err
		}
		if err := writePNGFile(filepath.Join(outDir, "diff.png"), heatmap); err != nil {
			return err
		}
		rep.OutDir = outDir
	}

	if f.asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	printWebrefSummary(os.Stdout, f.sub, rep.URL, rep.Viewport, rep.NetDeltas, rep.BoxDeltas, rep.PixReport, rep.OutDir)
	return nil
}

func printWebrefSummary(w io.Writer, sub, targetURL, viewport string, netDeltas []webref.NetDelta, boxDeltas []webref.BoxDelta, pix *webref.PixDiffReport, outDir string) {
	fmt.Fprintf(w, "webref %s %s (%s)\n", sub, targetURL, viewport)
	if sub == "netdiff" || sub == "diff" {
		fmt.Fprintf(w, "\n[netdiff] %d divergences\n", len(netDeltas))
		for _, d := range netDeltas {
			fmt.Fprintf(w, "  - %s\n", d.Summary)
		}
	}
	if sub == "boxdiff" || sub == "diff" {
		fmt.Fprintf(w, "\n[boxdiff] %d root diverging boxes\n", len(boxDeltas))
		limit := min(len(boxDeltas), 25)
		for _, d := range boxDeltas[:limit] {
			fmt.Fprintf(w, "  - %s: chrome=(%.0f,%.0f %.0fx%.0f) purego=(%.0f,%.0f %.0fx%.0f)",
				d.Path, d.RefRect.X, d.RefRect.Y, d.RefRect.W, d.RefRect.H,
				d.GotRect.X, d.GotRect.Y, d.GotRect.W, d.GotRect.H)
			if d.SuppressedDescendants > 0 {
				fmt.Fprintf(w, " (+%d descendants)", d.SuppressedDescendants)
			}
			fmt.Fprintln(w)
			for prop, pair := range d.StyleDeltas {
				fmt.Fprintf(w, "      style %s: chrome=%q purego=%q\n", prop, pair[0], pair[1])
			}
		}
		if len(boxDeltas) > limit {
			fmt.Fprintf(w, "  ... and %d more\n", len(boxDeltas)-limit)
		}
	}
	if pix != nil {
		fmt.Fprintf(w, "\n[pixdiff] %.2f%% mismatch (%d / %d px) -> %s\n",
			pix.MismatchPct, pix.ChangedPixels, pix.TotalPixels, outDir)
		limit := min(len(pix.BoxMismatches), 10)
		for _, b := range pix.BoxMismatches[:limit] {
			fmt.Fprintf(w, "  - %s: %.1f%% (%d px)\n", b.Path, b.MismatchPct, b.ChangedPixels)
		}
	}
}

func writePNGFile(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// authCheckFlags are webref authcheck's arguments.
type authCheckFlags struct {
	sites    []string
	email    string
	user     string
	outDir   string
	wait     time.Duration
	headful  bool
	noChrome bool
	asJSON   bool
	viaGo    bool
	ua       string
}

func parseAuthCheckArgs(args []string) (authCheckFlags, error) {
	f := authCheckFlags{email: "test@gmail.com", user: "testuser", outDir: "bin/webref/authcheck", wait: 15 * time.Second}
	var siteArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			siteArgs = append(siteArgs, a)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		switch name {
		case "headful", "no-chrome", "json", "via-go":
			on := !hasVal || (val != "false" && val != "0")
			switch name {
			case "headful":
				f.headful = on
			case "no-chrome":
				f.noChrome = on
			case "json":
				f.asJSON = on
			case "via-go":
				f.viaGo = on
			}
			continue
		case "password", "pass", "passwd", "secret":
			return f, fmt.Errorf("webref authcheck: --%s is not accepted: authcheck stops at the password prompt and never types a password", name)
		}
		if !hasVal {
			if i+1 >= len(args) {
				return f, fmt.Errorf("webref authcheck: %s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "email":
			f.email = val
		case "user":
			f.user = val
		case "ua":
			f.ua = val
		case "out":
			f.outDir = val
		case "wait":
			d, err := time.ParseDuration(val)
			if err != nil || d <= 0 {
				return f, fmt.Errorf("webref authcheck: invalid --wait %q", val)
			}
			f.wait = d
		default:
			return f, fmt.Errorf("webref authcheck: unknown flag --%s", name)
		}
	}
	sites, err := webref.ParseAuthSites(siteArgs)
	if err != nil {
		return f, err
	}
	f.sites = sites
	if err := webref.ValidateTestIdentifier("email", f.email); err != nil {
		return f, err
	}
	if err := webref.ValidateTestIdentifier("user", f.user); err != nil {
		return f, err
	}
	return f, nil
}

func webrefAuthCheckCmd(r *Run, args []string) error {
	f, err := parseAuthCheckArgs(args)
	if err != nil {
		return err
	}
	rep, err := webref.RunAuthCheck(r.ctx, webref.AuthCheckOptions{
		Sites:    f.sites,
		Email:    f.email,
		User:     f.user,
		OutDir:   r.Path(f.outDir),
		NoChrome: f.noChrome,
		Headful:  f.headful,
		ViaGo:    f.viaGo,
		GoFarUA:  f.ua,
		Wait:     f.wait,
		Log:      os.Stderr,
	})
	if rep != nil {
		if f.asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			webref.PrintAuthCheck(os.Stdout, rep)
			fmt.Printf("\nlogs, screenshots and report.json: %s\n", rep.OutDir)
		}
	}
	return err
}
