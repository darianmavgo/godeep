package v8

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// TestStopEndless: a script that never ends lets the garbage collector run and
// stops when its page is closed, in every tier.
func TestStopEndless(t *testing.T) {
	warm := `function add(a,b){return a+b} function mk(i){let c=()=>i; return c} function O(x){this.x=x}
function g(n){let s=0;for(let i=0;i<n;i++){s=add(s,i)|0;s+=mk(i)();s+=new O(i).x;s|=0}return s}
function ping(n){return n<=0?0:add(ping(n-1),ping(n-2))}
for(let i=0;i<3000;i++){g(20);ping(6)}
`
	for name, src := range map[string]string{
		"loop":        `for(;;);`,
		"hot loop":    `(function(){let s=0;for(;;)s=(s+1)|0})()`,
		"float loop":  `(function(){let s=0.5;while(true)s*=1.0000001})()`,
		"direct call": `g(1e18)`,
		"recursion":   `ping(200)`,
		"closures":    `(function(){for(;;){let k=1;add(mk(k)(),k)}})()`,
		"try":         `for(;;){try{g(1e18)}catch(e){}finally{}}`,
		"methods":     `(function(){let a=[1,2,3];for(;;)a.map(x=>add(x,1)).join("").charCodeAt(0)})()`,
		"sort":        `for(;;)[3,2,1].sort((a,b)=>add(a,-b))`,
		"generator":   `for(const x of (function*(){for(;;)yield 1})())add(x,1)`,
		"jobs":        `(function f(){Promise.resolve().then(f)})()`,
		"async":       `(async()=>{for(;;){await 1;g(10)}})()`,
		"replace":     `for(;;)"aaaa".replace(/a/g,m=>add(m,"b"))`,
		"getter":      `(function(){const o={get x(){return add(1,2)}};for(;;)o.x})()`,
	} {
		t.Run(name, func(t *testing.T) {
			iso := NewIsolate(DefaultTierConfig())
			if _, err := iso.Eval(context.Background(), warm); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := iso.Eval(ctx, src)
				if err == nil {
					err = iso.DrainMicrotasks(ctx)
				}
				done <- err
			}()
			time.Sleep(100 * time.Millisecond)
			s := time.Now()
			runtime.GC()
			gc := time.Since(s)
			s = time.Now()
			cancel()
			select {
			case err := <-done:
				t.Logf("collection %v, stopped after %v: %v", gc, time.Since(s), err)
			case <-time.After(10 * time.Second):
				t.Fatalf("still running 10 s after the cancel (collection %v)", gc)
			}
		})
	}
}
