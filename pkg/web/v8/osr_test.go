package v8

import "testing"

// TestLoopEntry runs functions once, whose loops go on in Turboshaft code:
// what the frame knows has to get there, and back when that code gives up.
func TestLoopEntry(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"sum", `(function(){let s=0;for(let i=0;i<20000;i++)s+=i;return s})()`, "199990000"},
		{"arguments", `(function(a,b){for(let i=0;i<20000;i++)a+=b;return a+arguments[1]+arguments.length})(1,2)`, "40005"},
		{"this", `(function(){for(let i=0;i<20000;i++)this.n++;return this.n}).call({n:5})`, "20005"},
		{"nested", `(function(){let s=0;for(let k=0;k<50;k++){for(let i=0;i<1000;i++)s+=i&k;s++}return s})()`, "OLD"},
		{"three deep", `(function(){let s=0,t="";for(let a=0;a<5;a++){for(let b=0;b<5;b++){for(let c=0;c<2000;c++)s+=a*b+c;t+=b}t+="|"}return s+t})()`, "5017500001234|01234|01234|01234|01234|"},
		{"gives up", `(function(){let s=0;for(let i=0;i<30000;i++){s+=i==25000?"x":1}return s})()`, "OLD"},
		{"gives up often", `(function(){let s=0;const v=[1,2.5,"q",{valueOf(){return 3}},null,true];for(let i=0;i<60000;i++){const x=v[i/10000|0];s=i%10000==0?0:s+x}return s})()`, "9999"},
		{"closures", `(function(){const f=[];for(let i=0;i<9000;i++){if(i%3000==0)f.push(()=>i)}return f.map(g=>g()).join()})()`, "0,3000,6000"},
		{"closure writes", `(function(){let n=0;const inc=()=>{n+=2};for(let i=0;i<9000;i++){inc();n--}return n})()`, "9000"},
		{"in a try", `(function(){let s=0;try{for(let i=0;;i++){s+=i;if(i==9000)throw new Error("e"+i)}}catch(e){return e.message+s}finally{s=0}})()`, "e900040504500"},
		{"try in it", `(function(){let s=0;for(let i=0;i<9000;i++){try{if(i%1000==999)throw i;s++}catch(e){s+=e}}return s})()`, "OLD"},
		{"try around and in", `(function(){let n=0;try{for(let i=0;i<9000;i++){try{if(i==8000)null.x}finally{n++}}}catch(e){return e.name+n}})()`, "TypeError8001"},
		{"while true", `(function(){let i=0;while(true){if(++i>9000)return i}})()`, "9001"},
		{"labels", `(function(){let n=0;out:for(let a=0;a<9000;a++){for(let b=0;b<3;b++){if(b==1)continue out;n++}}return n})()`, "9000"},
		{"for of", `(function(){let s=0;for(const x of Array.from({length:9000},(_,i)=>i))s+=x;return s})()`, "40495500"},
		{"for in", `(function(){const o={};for(let i=0;i<5000;i++)o["k"+i]=i;let s=0;for(const k in o)s+=o[k];return s})()`, "12497500"},
		{"new.target", `(function(){function F(){let n=0;for(let i=0;i<9000;i++)n+=new.target===F?1:0;this.n=n}return new F().n})()`, "9000"},
		{"derived", `(function(){class A{constructor(){this.a=1}}class B extends A{constructor(){let n=0;for(let i=0;i<9000;i++)n++;super();for(let i=0;i<9000;i++)this.a+=1;this.n=n}}const b=new B;return b.a+b.n})()`, "18001"},
		{"not set yet", `(function(){try{for(let i=0;i<9000;i++){if(i==8999)y;}let y=1}catch(e){return e.name}})()`, "ReferenceError"},
		{"minus zero", `(function(){let z=1;for(let i=0;i<9000;i++)z=i<8000?1:-0*1;return 1/z})()`, "-Infinity"},
		{"overflow", `(function(){let z=1;for(let i=0;i<9000;i++)z+=1e6;return z})()`, "9000000001"},
		{"a loop at the start", `(function(n){while(n-->0);return n})(9000)`, "-1"},
		{"calls itself", `(function f(d){let s=0;for(let i=0;i<3000;i++)s+=1;return d?s+f(d-1):s})(6)`, "21000"},
		{"rest", `(function(...a){let s=0;for(let i=0;i<9000;i++)s+=a[i%3];return s+a.length})(1,2,3)`, "18003"},
		{"top level", `var s=0;for(var i=0;i<9000;i++)s+=i;s`, "40495500"},
	} {
		run := func(fast bool) string {
			cfg := DefaultTierConfig()
			if !fast {
				cfg.TurboshaftThreshold = 1 << 40
			}
			iso := NewIsolate(cfg)
			v, err := iso.Eval(t.Context(), c.src)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			if fast != (iso.LoopEntries > 0) {
				t.Errorf("%s: entered %d loops", c.name, iso.LoopEntries)
			}
			return v.ToString()
		}
		want := c.want
		if want == "OLD" { // what the other tiers say
			want = run(false)
		} else if got := run(false); got != want {
			t.Errorf("%s: %s without Turboshaft, want %s", c.name, got, want)
		}
		if got := run(true); got != want {
			t.Errorf("%s: %s, want %s", c.name, got, want)
		}
	}
}
