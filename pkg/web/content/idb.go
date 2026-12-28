package content

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/darianmavgo/gomium/web/idb"
)

// idbHub is what p's profile has for indexedDB. The pages that hear each other's
// broadcast channels share it.
func (p *Page) idbHub() *idb.Hub {
	if p.idb != nil {
		return p.idb
	}
	if p.storageKey() == "" { // nobody else can have the same databases
		p.idb = idb.New(nil)
		return p.idb
	}
	if p.broadcast == nil {
		p.broadcast = NewBroadcastBus()
		p.broadcast.Register(p)
	}
	b := p.broadcast
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idb == nil {
		var save idb.Saver
		if p.store != nil {
			save = p.store.IDB(context.WithoutCancel(p.ctxOrBG())) // other pages go on with it
		}
		b.idb = idb.New(save)
		b.idb.Changed = func(key, name, store string) {
			what := SiteDatabaseList
			if store != "" {
				what = SiteDatabaseStore
			}
			b.sites.changed(SiteChange{What: what, Key: key, Database: name, Store: store})
		}
	}
	p.idb = b.idb
	return p.idb
}

func sortedNames(m map[string]uint64) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// idbHost is what scripts ask of indexedDB. An error is a string that begins
// with "!".
func (p *Page) idbHost(a []any) any {
	v, err := p.idbCall(a)
	if err != nil {
		return "!" + err.Error()
	}
	return v
}

func (p *Page) idbCall(a []any) (any, error) {
	str := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	num := func(i int) int {
		if i < len(a) {
			return toIntAny(a[i])
		}
		return 0
	}
	yes := func(i int) bool { return i < len(a) && a[i] == true }
	bounds := func(i int) idb.Range {
		return idb.Range{Lower: str(i), Upper: str(i + 1), LowerOpen: yes(i + 2), UpperOpen: yes(i + 3)}
	}
	h := p.idbHub()
	what := str(0)
	switch what {
	case "open", "delete", "list":
		if p.opaque {
			return nil, fmt.Errorf("SecurityError:access to the Indexed Database API is denied in this context.")
		}
		if p.broadcast != nil && p.storageKey() != "" {
			p.broadcast.sites.use(p.placeKey())
		}
	}
	// A page that is only being loaded waits for the answers.
	rt := p.Runtime
	started := func(id int) {
		if p.idbWaits[id] {
			delete(p.idbWaits, id)
			rt.Done()
		}
	}
	waits := false
	tell := func(event string, args ...any) {
		args = append([]any{event}, args...)
		for i, v := range args {
			if n, ok := v.(uint64); ok {
				args[i] = float64(n)
			}
		}
		p.post(func() {
			switch event {
			case "start":
				started(args[1].(int))
			case "success", "upgrade", "error", "deleted":
				if waits {
					waits = false
					rt.Done()
				}
			}
			_, _ = p.Runtime.Call("__idb", args...)
		})
	}
	switch what {
	case "open":
		waits = true
		rt.Begin()
		return h.Open(p.placeKey(), str(1), uint64(max(0, toFloatAny(a[2]))), p, tell), nil
	case "delete":
		waits = true
		rt.Begin()
		return h.Delete(p.placeKey(), str(1), p, tell), nil
	case "opened":
		h.Opened(num(1))
	case "heard":
		h.Heard(num(1), num(2))
	case "close":
		h.Close(num(1))
	case "list":
		m, err := h.List(p.placeKey())
		if err != nil {
			return nil, fmt.Errorf("UnknownError:%w", err)
		}
		out := [][]any{}
		for _, n := range sortedNames(m) {
			out = append(out, []any{n, m[n]})
		}
		b, _ := json.Marshal(out)
		return string(b), nil
	case "begin":
		var stores []string
		if len(a) > 3 {
			if l, ok := a[3].([]any); ok {
				for _, s := range l {
					stores = append(stores, fmt.Sprint(s))
				}
			}
		}
		id, err := h.Begin(num(1), yes(2), stores)
		if err == nil {
			if p.idbWaits == nil {
				p.idbWaits = map[int]bool{}
			}
			p.idbWaits[id] = true
			rt.Begin()
		}
		return id, err
	case "commit":
		return nil, h.Commit(num(1))
	case "abort":
		started(num(1))
		h.Abort(num(1))
	case "find":
		q := idb.Query{Tx: num(1), Store: num(2), Index: num(3), Range: bounds(4), Prev: yes(8), Unique: yes(9), Limit: num(10), Values: yes(11)}
		if len(a) > 12 {
			q.After = &idb.Row{Key: str(12), Primary: str(13)}
			q.To, q.ToPrimary, q.Skip = str(14), str(15), num(16)
		}
		rows, err := h.Find(q)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(rows))
		for i, r := range rows {
			out[i] = []any{r.Key, r.Primary, r.Value}
		}
		return out, nil
	case "count":
		return h.Count(num(1), num(2), num(3), bounds(4))
	case "nextKey":
		return h.NextKey(num(1), num(2))
	case "old":
		m, err := h.Old(num(1))
		if err != nil || len(m) == 0 {
			return nil, err
		}
		b, _ := json.Marshal(m)
		return string(b), nil
	case "seen":
		return nil, h.Seen(num(1), num(2), toFloatAny(a[3]))
	case "put":
		var keys map[int][]string
		if s := str(5); s != "{}" {
			_ = json.Unmarshal([]byte(s), &keys)
		}
		return nil, h.Put(num(1), num(2), str(3), str(4), keys, yes(6))
	case "remove":
		return nil, h.Remove(num(1), num(2), bounds(3))
	case "createStore":
		return h.CreateStore(num(1), str(2), str(3), yes(4))
	case "deleteStore":
		return nil, h.DeleteStore(num(1), num(2))
	case "rename":
		return nil, h.Rename(num(1), num(2), num(3), str(4))
	case "createIndex":
		return h.CreateIndex(num(1), num(2), str(3), str(4), yes(5), yes(6))
	case "deleteIndex":
		return nil, h.DeleteIndex(num(1), num(2), num(3))
	case "fill":
		var keys map[string][]string
		_ = json.Unmarshal([]byte(str(4)), &keys)
		return nil, h.Fill(num(1), num(2), num(3), keys)
	}
	return nil, nil
}
