//go:build godeep

package gooutside

import (
	"context"
	"time"
)

func queryHostTailscale(context.Context) TailscaleSnapshot {
	return TailscaleSnapshot{Updated: time.Now()}
}
