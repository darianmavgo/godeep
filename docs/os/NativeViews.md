# Native views: godeep renders every page

A native UI (Windows WPF, Linux Qt, macOS SwiftUI) shows pages that godeep
renders. godeep keeps each page's data, its templates and what each input
means. The UI loads what it is given, updates it in place, and sends back
what the person did. This is rule 6 of the one-app skill
(`.claude/skills/one-app`).

## Pieces

| Piece | Where |
|---|---|
| Templates, one package per markup, with html/template's API (`New`, `Parse`, `Execute`, `Funcs`, `ParseFS`, `Must`, a trusted type) and contextual escaping | `xaml/template`, `qml/template`, `swiftui/template`; shared escaper `internal/ctxtmpl` |
| Read rendered markup back as a component tree; diff two renders into patches | each package's `ParseDoc`; `pkg/uitree` (`Diff`) |
| Views: data, templates per format, input handling, the watch loop | `pkg/uiview` |
| The views godeep offers and their templates | `kernel/hostipc_views.go`, `kernel/views/<view>.{xaml,qml,swiftui}` |
| Wire | `pkg/hostipc`: `ui.view` (`UIViewParams` → `UIViewFrame` stream), `ui.input` (`UIInputParams` → `UIInputResult`) |
| Qt host | `linux-app/src/viewhost.{h,cpp}` (`GoDeepView` QML type) |
| WPF host | `windows-app/src/GoDeep.UI/Controls/GoDeepView.cs` |
| SwiftUI host | `mac-app/Sources/GoDeepKit/ViewDoc.swift` (parser and patches, no UI), `mac-app/Sources/GoDeepApp/DocView.swift` (renderer) |

## Protocol

1. The UI opens `ui.view {view, format}`, where format is `xaml`, `qml` or `swiftui`.
2. The first frame is `full` and carries the whole document.
3. godeep renders again every interval and after any `ui.input`. When the
   result differs, it sends patches to components found by id: `x:Name`
   (XAML), `objectName` (QML) or `.id("…")` (SwiftUI).
   - `set id prop value` changes a literal property in place.
   - `replace id markup` rebuilds the nearest component with an id when a
     part without an id or a binding changed.
   - A new full frame is sent when the root changes.
4. If a patch names an id the UI can't find, the UI reopens the stream
   and gets a whole document again.
5. Input is `ui.input {view, id, event, value}`.
   - Events are `click`, `submit` and `change`.
   - A click carries the view's text fields as a JSON object
     `{id: text}`.
   - The view's `Input` decides what the input does. The note it returns
     shows up in the view on every open copy.

## Escaping

Every `{{action}}` is escaped for where it lands:

- **XAML:** values in attributes and text are escaped as XML. An attribute
  value that starts with `{` gets a `{}` prefix, so data can't become a
  markup extension.
- **QML:** a value in code becomes a JSON literal. Inside a string it is
  escaped as string content.
- **SwiftUI:** a value in code becomes a Swift literal. Inside a string it
  is escaped so no `\(` interpolation can form.
- **Errors at the first `Execute`:** an action inside a comment, a
  template literal or a multi-line string.

## Status (2026-12-10)

- Focus is the first view, and Linux, Windows and macOS show it.
- The Qt host is tested against a real daemon: `linux-app` `bin/test`,
  `viewHostPatchesInPlace`.
- The WPF and SwiftUI hosts have not been compiled. They need a Windows
  build, and a Mac build plus `godeep-checks` (`viewDocChecks`).
- iOS has no Focus page yet.
