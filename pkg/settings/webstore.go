package settings

import (
	"context"
	"encoding/json"

	webstore "github.com/darianmavgo/gomium/web/store"
)

var (
	_ webstore.Store    = (*Store)(nil)
	_ webstore.Cache    = Cache{}
	_ webstore.WorkerTx = (*WebWorkerTx)(nil)
)

// PkgGet implements webstore.Store.
func (s *Store) PkgGet(ctx context.Context, pkg, key string, v any) (bool, error) {
	return s.Get(ctx, Package(pkg), key, v)
}

// PkgSet implements webstore.Store.
func (s *Store) PkgSet(ctx context.Context, pkg, key string, v any) error {
	return s.Put(ctx, Package(pkg), key, v)
}

// PkgDelete implements webstore.Store.
func (s *Store) PkgDelete(ctx context.Context, pkg, key string) error {
	return s.Delete(ctx, Package(pkg), key)
}

// PkgList implements webstore.Store.
func (s *Store) PkgList(ctx context.Context, pkg string) (map[string]json.RawMessage, error) {
	items, err := s.List(ctx, Package(pkg))
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(items))
	for _, item := range items {
		out[item.Key] = item.Value
	}
	return out, nil
}

// WebCache implements webstore.Store.
func (s *Store) WebCache(ns string) webstore.Cache {
	return s.Cache(ns)
}

// SaveWebWorkersTx implements webstore.Store.
func (s *Store) SaveWebWorkersTx(ctx context.Context, fn func(webstore.WorkerTx)) error {
	return s.SaveWebWorkers(ctx, func(tx *WebWorkerTx) {
		fn(tx)
	})
}
