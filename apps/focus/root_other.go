//go:build !godeep && !linux && !windows && !(darwin && !ios)

package focus

import (
	"context"
	"errors"
)

var errNoRoot = errors.New("focus: applying a block to the whole system isn't supported here; godeep's own network holds it")

func rootApply(RootPlan, []string) (RootResult, error)      { return RootResult{}, errNoRoot }
func rootEnd() error                                        { return errNoRoot }
func elevate(context.Context, string, string, string) error { return errNoRoot }
func hostBoot() string                                      { return "" }
