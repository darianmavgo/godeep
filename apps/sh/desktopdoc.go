package sh

import (
	"context"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/gdl"
	"godeep/pkg/settings"
)

// uiPoll is how often the desktop checks whether godeep.db changed so an edit
// (shell ui, settings sql -w, sqlite3 on another machine) shows up on screen.
const uiPoll = time.Second

// watchBarDoc draws the bar from document "bar" in godeep.db: seeded from
// the image (wm.Doc) unless someone saved their own, and re-read when
// ChangeToken advances. Without the database (no GODEEPDATA) it draws the
// built-in one; a document that doesn't load keeps the last good one on screen
// and says why in the kernel log, once per change.
func watchBarDoc(ctx context.Context, env Env, p *proc.Proc, m *wm.Manager) {
	logf := func(f string, a ...any) {
		if env.Log != nil {
			env.Log.Printf("desktop: "+f, a...)
		}
	}
	builtin, err := wm.Doc("bar")
	if err != nil {
		logf("built-in bar.gdl: %v (the Go bar is drawn)", err)
		return
	}
	_ = m.SetBarDoc(ctx, builtin)
	st, err := godeepDB(ctx, env)
	if err != nil {
		return // no database: the built-in document stays
	}
	if _, err := st.SeedUIDoc(ctx, builtin); err != nil {
		logf("ui: seeding bar: %v", err)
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
	syncDateFormat(ctx)
	p.Go(func(pctx context.Context) {
		shown := gdl.Format(builtin)
		lastErr := ""
		var lastTok settings.ChangeToken
		hasTok := false
		tk := time.NewTicker(uiPoll)
		defer tk.Stop()
		for {
			tok := st.ChangeToken()
			if !hasTok || tok != lastTok {
				hasTok = true
				lastTok = tok
				syncDateFormat(pctx)
				d, err := st.UIDoc(pctx, "bar")
				switch {
				case err != nil:
					if pctx.Err() != nil {
						return
					}
					if msg := err.Error(); msg != lastErr {
						logf("ui: bar: %v (keeping the last good one)", err)
						lastErr = msg
					}
				default:
					lastErr = ""
					if f := gdl.Format(d); f != shown {
						if m.SetBarDoc(pctx, d) == nil {
							shown = f
						}
					}
				}
			}
			select {
			case <-tk.C:
			case <-pctx.Done():
				return
			}
		}
	})
}
