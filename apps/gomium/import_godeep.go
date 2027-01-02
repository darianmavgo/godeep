//go:build godeep

package gomium

import (
	"context"
	"errors"

	"godeep/pkg/settings"
)

// DiscoverImportSources returns nil on bare-metal godeep, where no other
// host browsers are installed.
func DiscoverImportSources() []ImportSource { return nil }

// FindImportSource reports that host browser profiles are not present on bare metal.
func FindImportSource(string) (ImportSource, error) {
	return ImportSource{}, errors.New("no host browser profiles on bare-metal godeep")
}

// ImportProfile is not supported on bare-metal godeep.
func ImportProfile(context.Context, *settings.Store, ImportSource, ImportOptions) (ImportResult, error) {
	return ImportResult{}, errors.New("host browser import is not available on bare-metal godeep")
}

// ImportBookmarksHTMLFile is not supported via OS paths on bare-metal godeep.
func ImportBookmarksHTMLFile(context.Context, *settings.Store, string) (ImportResult, error) {
	return ImportResult{}, errors.New("file path import is not available on bare-metal godeep")
}

// InspectImportSource returns an empty preview on bare-metal godeep.
func InspectImportSource(_ context.Context, src ImportSource) ImportPreview {
	return ImportPreview{Source: src}
}
