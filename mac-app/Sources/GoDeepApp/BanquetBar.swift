import AppKit
import GoDeepKit
import SwiftUI

/// The Banquet Bar, as in sqlswift (docs/BanquetSwift.md): one always
/// editable address field across the top of the window. The page is the
/// source of truth: the field shows where you are as a Banquet URL
/// (kernel.db/procs/name,-goroutines?where=goroutines>3,
/// godeep.db/settings/-updated, GODEEPDATA/godeep/) and is rewritten
/// whenever the page, its table's columns, sort or filter change. While
/// it has focus it is never rewritten; Return goes to what was typed,
/// Escape (or leaving it) puts the current address back. ⌘L focuses it.
struct BanquetBar: View {
    @EnvironmentObject var app: AppModel
    @AppStorage("ui.sidebar") private var showSidebar = true

    var body: some View {
        HStack(spacing: 8) {
            barButton("sidebar.left", active: showSidebar, help: "Show or hide the sidebar (⌥⌘S)") {
                withAnimation(.easeInOut(duration: 0.15)) { showSidebar.toggle() }
            }
            .keyboardShortcut("s", modifiers: [.command, .option])
            AddressSource { url in BanquetAddressField(url: url) }
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .background(Color.gdHead)
        .overlay(alignment: .bottom) { Rectangle().fill(Color.gdRule).frame(height: 1) }
    }

    private func barButton(_ icon: String, active: Bool, help: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: icon).font(.system(size: 11, weight: .semibold))
                .frame(width: 28, height: 26)
                .background(RoundedRectangle(cornerRadius: 6).fill(active ? Color.accentColor.opacity(0.16) : Color(nsColor: .controlBackgroundColor)))
                .overlay(RoundedRectangle(cornerRadius: 6).stroke(active ? Color.accentColor.opacity(0.6) : Color(nsColor: .separatorColor).opacity(0.65), lineWidth: 1))
                .foregroundStyle(active ? Color.accentColor : Color.primary)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help)
    }
}

// MARK: Page → address

/// Recomputes the address from the page and, when it has one, the page's
/// grid (observed directly, so the bar never lags the table).
private struct AddressSource<Content: View>: View {
    @EnvironmentObject var app: AppModel
    let content: (String) -> Content

    var body: some View {
        if let id = AppModel.primaryGrid(app.page) {
            GridAddress(grid: app.grid(id), content: content)
        } else {
            content(GoDeepAddress.pageURL(app.page.rawValue, columns: [], visible: [], sort: [], filter: ""))
        }
    }
}

private struct GridAddress<Content: View>: View {
    @EnvironmentObject var app: AppModel
    @ObservedObject var grid: GridModel
    @AppStorage("sql.db") private var sqlDB = ""
    @AppStorage("files.path") private var filesPath = "host:"
    let content: (String) -> Content

    var body: some View {
        let all = grid.shaped.columns.map(\.name)
        let visible = all.filter { !grid.hidden.contains($0) }
        let url: String
        switch app.page {
        case .sql:
            url = GoDeepAddress.databaseURL(dbPath: sqlDB, table: app.sqlTable, columns: all, visible: visible, sort: grid.sortKeys, filter: grid.filterText)
        case .files:
            url = GoDeepAddress.folderURL(filesPath)
        default:
            url = GoDeepAddress.pageURL(app.page.rawValue, columns: all, visible: visible, sort: grid.sortKeys, filter: grid.filterText)
        }
        return content(url)
    }
}

// MARK: The field

struct BanquetAddressField: View {
    @EnvironmentObject var app: AppModel
    let url: String
    @State private var text = ""
    @State private var error: String?
    @State private var copied = false
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: icon).font(.system(size: 11)).foregroundStyle(Color.gdDim)
            TextField("kernel.db/procs/-goroutines · godeep.db/settings · GODEEPDATA/godeep/", text: $text)
                .textFieldStyle(.plain)
                .font(.system(size: 12.5, design: .monospaced))
                .focused($focused)
                .onSubmit(submit)
                .onExitCommand { text = url; error = nil; focused = false }
            if let error {
                Text(error).font(.system(size: 11)).foregroundStyle(Color.gdError).lineLimit(1)
                    .help(error)
            }
            Button {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(url, forType: .string)
                copied = true
                Task { try? await Task.sleep(nanoseconds: 1_200_000_000); copied = false }
            } label: {
                Image(systemName: copied ? "checkmark" : "doc.on.doc").font(.system(size: 11))
            }
            .buttonStyle(.plain)
            .foregroundStyle(copied ? Color.gdOK : Color.gdDim)
            .help("Copy this address")
        }
        .padding(.horizontal, 9).frame(height: 28)
        .background(RoundedRectangle(cornerRadius: 7).fill(Color(nsColor: .textBackgroundColor)))
        .overlay(RoundedRectangle(cornerRadius: 7).stroke(focused ? Color.accentColor.opacity(0.8) : Color(nsColor: .separatorColor), lineWidth: focused ? 1.5 : 1))
        .onAppear { text = url }
        // The page is the source of truth, except while someone is typing.
        .onChange(of: url) { _, new in if !focused { text = new } }
        .onChange(of: focused) { _, f in if !f { text = url } }
        .background {
            Button("") { focused = true }.keyboardShortcut("l", modifiers: .command).hidden()
        }
    }

    private var icon: String {
        if url.hasPrefix(GoDeepAddress.kernelDataset) { return "cpu" }
        if url.hasSuffix("/") { return "folder" }
        return "cylinder.split.1x2"
    }

    private func submit() {
        if let e = app.go(to: text) {
            error = e
        } else {
            error = nil
            focused = false
        }
    }
}
