// SPDX-License-Identifier: Unlicense OR MIT

// godeep runs on Apple keyboards: shortcuts are Command, as on darwin.
// (Not named mod_godeep.go: a host toolchain that doesn't know GOOS
// godeep would then build it everywhere.)

//go:build godeep

package key

// ModShortcut is the platform's shortcut modifier, usually the ctrl
// modifier. On Apple platforms it is the cmd key.
const ModShortcut = ModCommand

// ModShortcut is the platform's alternative shortcut modifier,
// usually the ctrl modifier. On Apple platforms it is the alt modifier.
const ModShortcutAlt = ModAlt
