package sh

import (
	"context"
	"time"

	"godeep/apps/deskmode"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/gdl"
	"godeep/pkg/settings"
)

// uiPoll is how often the desktop checks whether godeep.db changed so an edit
// (shell ui, settings sql -w, sqlite3 on another machine) shows up on screen.
const uiPoll = time.Second

// watchBarDoc draws the bar from the mode's document in godeep.db: seeded
// from the image (wm.Doc) unless someone saved their own, and read again when
// ChangeToken advances or the mode changes. Without the database (no
// GODEEPDATA) it draws the built-in one; a document that doesn't load keeps
// the last good one on screen and says why in the kernel log, once per change.
func (dk *desktop) watchBarDoc(ctx context.Context, p *proc.Proc) {
	env, m := dk.env, dk.m
	logf := func(f string, a ...any) {
		if env.Log != nil {
			env.Log.Printf("desktop: "+f, a...)
		}
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		st = nil
	}
	if st != nil {
		for _, name := range deskmode.Names {
			b, err := deskmode.Builtin(name)
			if err == nil {
				var d *gdl.Doc
				if d, err = wm.Doc(b.Bar); err == nil {
					_, err = st.SeedUIDoc(ctx, d)
				}
			}
			if err != nil {
				logf("ui: seeding the bar of %s: %v", name, err)
			}
		}
	}
	lastDateFmt := ""
	syncDateFormat := func(dctx context.Context) {
		var df string
		if ok, err := st.Get(dctx, settings.ClockConfig, "date_format", &df); err == nil && ok {
			if layout := settings.FormatTimeLayout(df); layout != lastDateFmt {
				if m.SetDateFormat(dctx, layout) == nil {
					lastDateFmt = layout
				}
			}
		} else if err == nil && lastDateFmt != "" {
			if m.SetDateFormat(dctx, "") == nil {
				lastDateFmt = ""
			}
		}
	}
	var (
		shown, lastErr, name string
		lastTok              settings.ChangeToken
	)
	look := func(dctx context.Context) {
		want := dk.mode.Load().Bar
		var tok settings.ChangeToken
		if st != nil {
			tok = st.ChangeToken()
		}
		if want == name && tok == lastTok {
			return
		}
		name, lastTok = want, tok
		var d *gdl.Doc
		var err error
		if st != nil {
			syncDateFormat(dctx)
			d, err = st.UIDoc(dctx, name)
		}
		if d == nil && (shown == "" || st == nil) { // nothing better to show
			if b, berr := wm.Doc(name); berr == nil {
				d = b
			}
		}
		if err != nil && dctx.Err() == nil && err.Error() != lastErr {
			lastErr = err.Error()
			logf("ui: %s: %v (keeping the last good bar)", name, err)
		}
		if d == nil {
			return
		}
		if f := gdl.Format(d); f != shown && m.SetBarDoc(dctx, d) == nil {
			shown = f
		}
	}
	look(ctx)
	p.Go(func(pctx context.Context) {
		tk := time.NewTicker(uiPoll)
		defer tk.Stop()
		for {
			select {
			case <-tk.C:
			case <-dk.barPoke:
			case <-pctx.Done():
				return
			}
			look(pctx)
		}
	})
}
