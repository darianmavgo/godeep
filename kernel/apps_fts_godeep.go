//go:build godeep

package kernel

import (
	"context"
	"strings"
)

func (s *hostIPCService) ensureAppsDB(ctx context.Context) (string, error) {
	return defaultAppsDBPath(), nil
}

func (s *hostIPCService) loadNavItems(ctx context.Context, activePage string) []navItem {
	out := builtinNavItems()
	for i := range out {
		out[i].Active = out[i].ID == activePage
	}
	return out
}

func (s *hostIPCService) searchAppsFTS(ctx context.Context, query string) ([]appSearchHit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []appSearchHit
	for _, e := range s.collectSearchEntries(ctx) {
		if q != "" &&
			!strings.Contains(strings.ToLower(e.Title), q) &&
			!strings.Contains(strings.ToLower(e.Summary), q) &&
			!strings.Contains(strings.ToLower(e.Category), q) {
			continue
		}
		out = append(out, appSearchHit{
			ID:       e.ID,
			Kind:     e.Kind,
			Title:    e.Title,
			Category: e.Category,
			Summary:  e.Summary,
			Address:  e.Address,
		})
		if len(out) >= 50 {
			break
		}
	}
	return out, nil
}
