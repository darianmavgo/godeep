package template

import "godeep/pkg/uitree"

func diff(a, b *uitree.Node, src string) ([]uitree.Patch, bool) { return uitree.Diff(a, b, src) }
