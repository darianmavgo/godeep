//go:build gooutside

package gooutside_live

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestLiveV8 runs JavaScript in Gomium's engine (pkg/web/v8) on the godeep at
// GOOUTSIDE_TARGET, through the webterm builtin, and compares each answer with
// what Chromium gives. It opens no window and leaves the desktop alone; the
// target needs internet access for the page the scripts run in.
func TestLiveV8(t *testing.T) {
	cl, cleanup := dialLive(t)
	defer cleanup()
	const page = "https://example.com"
	for _, tc := range []struct{ name, js, want string }{
		{"dom", `document.querySelector("title").textContent`, `"Example Domain"`},
		{"class_private_extends", `(()=>{class A{#p=4;get p(){return this.#p}} class B extends A{get p(){return super.p+1}} return new B().p})()`, `5`},
		{"try_finally", `(()=>{let s="";try{null.x}catch(e){s+=e.name}finally{s+="!"}return s})()`, `"TypeError!"`},
		{"destructuring_spread", `(()=>{const {a,...r}={a:1,b:2,c:3};return [a,...Object.keys(r)].join()})()`, `"1,b,c"`},
		{"regexp_named_group", `"2026-12".replace(/(?<y>\d+)-(?<m>\d+)/,"$<m>/$<y>")`, `"12/2026"`},
		{"bigint", `(2n**100n).toString()`, `"1267650600228229401496703205376"`},
		{"float16array", `new Float16Array([1.5,2.25])[1]`, `2.25`},
		{"atomics", `(()=>{const a=new Int32Array(new SharedArrayBuffer(8));Atomics.add(a,0,5);return Atomics.load(a,0)})()`, `5`},
		{"group_by", `JSON.stringify(Object.groupBy([1,2,3],x=>x%2?"o":"e"))`, `"{\"o\":[1,3],\"e\":[2]}"`},
		{"generator", `(()=>{function*g(){let i=0;while(i<4)yield i++}return [...g()].join()})()`, `"0,1,2,3"`},
		{"intl", `new Intl.NumberFormat("en-US").format(1234567.5)`, `"1,234,567.5"`},
		// Hot enough to leave the interpreter, with integer and float phis.
		{"hot_int_loop", `(()=>{let s=0;for(let i=0;i<1000000;i++)s+=i%7;return s})()`, `2999997`},
		{"hot_float_loop", `(()=>{let s=0;for(let i=0;i<1000000;i++)s+=i*0.5;return String(s)})()`, `"249999750000"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			out, err := cl.Exec(ctx, "webterm --no-db --settle 100ms --eval '"+tc.js+"' "+page)
			if err != nil {
				t.Fatalf("webterm: %v", err)
			}
			for _, line := range strings.Split(string(out), "\n") {
				if !strings.HasPrefix(line, "Eval:") {
					continue
				}
				if got := strings.TrimSpace(line[strings.LastIndex(line, " -> ")+len(" -> "):]); got != tc.want {
					t.Fatalf("%s = %s, want %s", tc.js, got, tc.want)
				}
				return
			}
			t.Fatalf("no Eval line in:\n%s", out)
		})
	}
}
