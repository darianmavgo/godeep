package v8

import (
	"context"
	"strings"
	"testing"
)

func TestD8RealmPrivateAccess(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	iso.InstallD8Realm()
	_, err := iso.Eval(context.Background(), `
		class A { constructor(arg) { return arg; } }
		class B extends A {
			#b = 1;
			constructor(arg) { super(arg); }
			static getField(obj) { return obj.#b; }
		}
		const same = Realm.createAllowCrossRealmAccess();
		const g = Realm.global(same);
		new B(g);
		if (B.getField(g) !== 1) throw new Error("same-token access");
		Realm.detachGlobal(same);
		let detached = false;
		try { B.getField(g); } catch (e) { detached = e instanceof TypeError && /no access/.test(e.message); }
		if (!detached) throw new Error("detached global still accessible");
		const other = Realm.create();
		const foreign = Realm.global(other);
		let blocked = false;
		try { new B(foreign); } catch (e) { blocked = e instanceof TypeError && /no access/.test(e.message); }
		if (!blocked) throw new Error("foreign realm still accessible");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := iso.Eval(context.Background(), `Realm.detachGlobal(0)`); err == nil || !strings.Contains(err.Error(), "Invalid realm index") {
		t.Fatalf("detach main: %v", err)
	}
	v, err := iso.Eval(context.Background(), `
		const r = Realm.createAllowCrossRealmAccess();
		Realm.eval(r, "var n = 2; n + 3")
	`)
	if err != nil || v.ToString() != "5" {
		t.Fatalf("eval: %v %s", err, v.ToString())
	}
}
