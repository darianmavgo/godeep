package v8

import (
	"context"
	"errors"
	"testing"
	"time"

	"godeep/pkg/web/v8/value"
)

// asking asks for a every now and then until the test ends it.
func asking(iso *Isolate, a Ask) (end func()) {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				iso.Ask(a)
			}
		}
	}()
	return func() { close(stop); <-done }
}

// A running script answers whoever asks, in every tier, and goes on.
func TestAskWhileRunning(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	n, named := 0, 0
	iso.OnAsk(AskSample, func(Ctx) error {
		n++
		if l := iso.PageFrames(10); len(l) > 0 && l[0].Function == "busy" {
			named++
		}
		return nil
	})
	end := asking(iso, AskSample)
	v, err := iso.Eval(context.Background(), `function busy() { let s = 0; for (let i = 0; i < 30000000; i++) s = (s + i) | 0; return s } busy(); busy()`)
	end()
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind() == value.KindUndefined {
		t.Errorf("busy() = %v", v)
	}
	if n < 3 || named == 0 {
		t.Errorf("asked %d times, %d of them in busy", n, named)
	}
	iso.OnAsk(AskSample, nil)
	iso.Ask(AskSample)
	if _, err := iso.Eval(context.Background(), `for (let i = 0; i < 1000; i++); 1`); err != nil {
		t.Error(err)
	}
}

// A script that is ended can't catch that, and the next one runs.
func TestAskEnd(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	for name, src := range map[string]string{
		"loop":   `try { for (;;); } catch (e) { caught = 1 } finally { caught = 2 }`,
		"calls":  `function f() {} try { for (;;) f(); } catch (e) { caught = 1 }`,
		"native": `try { [1].forEach(() => { for (;;); }) } catch (e) { caught = 1 }`,
	} {
		tm := time.AfterFunc(20*time.Millisecond, func() { iso.Ask(AskEnd) })
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, err := iso.Eval(ctx, `var caught = 0; `+src)
		tm.Stop()
		cancel()
		if !errors.Is(err, Terminated) {
			t.Errorf("%s: %v", name, err)
		}
		iso.Unask(AskEnd)
		if v, err := iso.Eval(context.Background(), `String(caught)`); err != nil || v.Str() != "0" {
			t.Errorf("%s: caught %v, %v", name, v, err)
		}
	}
}
