package v8

import (
	"context"
	"testing"
	"time"
)

// A tokenizer matches at each place of a long text in turn. The time for one
// match must not grow with the text (V8 knows of each string if it is ASCII).
func TestTokenizeLongString(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	v, err := NewIsolate(DefaultTierConfig()).Eval(ctx, `
		const s = "foo bar(12); ".repeat(200000), sticky = /\w+|\W/y, global = /\w+/g;
		let n = 0, m = 0, k = 0;
		while (sticky.lastIndex < s.length && sticky.exec(s)) n++;
		while (global.test(s)) m++;
		for (let i = 0; i < 100000; i++) k += String(s).search(/bar/) + s.trim().length + s.match(/12/).index;
		[n, m, k].join()`)
	if err != nil || v.ToString() != "1600000,600000,260001100000" {
		t.Fatalf("%v %s", err, v.ToString())
	}
}
