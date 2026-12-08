package godev

import (
	"fmt"
	"os/exec"
	"runtime"
)

// iOS builds: GoDeepCore.xcframework (c-archive of cmd/godeep-ios + embedded
// kernel) and the SwiftUI app in ios-app/ (docs/ios/TargetiOS.md).
func init() {
	add("ios-xcframework", "build bin/ios-arm64/GoDeepCore.xcframework for iOS device + arm64 target", func(r *Run, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("ios-xcframework needs Xcode on macOS (current GOOS=%s)", runtime.GOOS)
		}
		if _, err := exec.LookPath("xcodebuild"); err != nil {
			return fmt.Errorf("xcodebuild not found: install Xcode")
		}
		if _, err := exec.LookPath("xcrun"); err != nil {
			return fmt.Errorf("xcrun not found: install Xcode Command Line Tools")
		}
		return r.Cmd(nil, r.Path("ios-app/bin/build-xcframework"))
	})

	add("ios", "build the iOS SwiftUI app (ios-app/) and GoDeepCore.xcframework", func(r *Run, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("ios builds a SwiftUI iOS app and needs Xcode on macOS (current GOOS=%s)", runtime.GOOS)
		}
		if _, err := exec.LookPath("xcodebuild"); err != nil {
			return fmt.Errorf("xcodebuild not found: install Xcode")
		}
		return r.Cmd(nil, r.Path("ios-app/bin/build"))
	})

	add("ios-test", "run Go tests for embedded/iOS packages (and GoDeepKit checks on macOS)", func(r *Run, _ []string) error {
		if err := r.Cmd(nil, "go", "test", "./board/hosted/", "./pkg/hostipc/", "./pkg/uitarget/", "./pkg/settings/", "./apps/focus/"); err != nil {
			return err
		}
		if runtime.GOOS == "darwin" {
			return r.Cmd(nil, r.Path("mac-app/bin/test"))
		}
		return nil
	})
}
