import GoDeepKit
import SwiftUI

struct FilesPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @AppStorage("ios.files.path") private var path = ""
    @State private var entries: [VFSEntry] = []
    @State private var volumes: [VolumeInfo] = []
    @State private var openedFile: VFSReadResult?
    @State private var error: String?
    @State private var newDirPrompt = false
    @State private var newDirName = ""

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Button {
                    path = parentPath(path)
                    Task { await load() }
                } label: {
                    Image(systemName: "arrow.up")
                }
                .disabled(path.isEmpty)

                TextField("Volumes (or VOLUME:path)", text: $path)
                    .font(.system(size: 12, design: .monospaced))
                    .textFieldStyle(.roundedBorder)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .onSubmit { Task { await load() } }

                Button {
                    newDirName = ""
                    newDirPrompt = true
                } label: {
                    Image(systemName: "folder.badge.plus")
                }
                .disabled(path.isEmpty)
            }
            .padding(10)
            .background(Color.gdHead)

            Divider()

            List {
                if let error {
                    Text(error)
                        .font(.caption)
                        .foregroundStyle(Color.gdError)
                }

                if path.isEmpty {
                    Section("Mounted Volumes") {
                        ForEach(volumes, id: \.name) { v in
                            Button {
                                path = "\(v.name):"
                                Task { await load() }
                            } label: {
                                HStack {
                                    Image(systemName: "externaldrive")
                                        .foregroundStyle(Color.gdAccent)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text("\(v.name):")
                                            .font(.subheadline.monospaced())
                                            .foregroundStyle(Color.gdInk)
                                        Text("\(v.type) · \(v.label)")
                                            .font(.caption2)
                                            .foregroundStyle(Color.gdDim)
                                    }
                                    Spacer()
                                    Pill(text: v.writable ? "rw" : "ro", tint: v.writable ? .gdOK : .gdDim)
                                }
                            }
                        }
                    }
                } else {
                    Section(path) {
                        ForEach(entries, id: \.path) { entry in
                            Button {
                                openEntry(entry)
                            } label: {
                                HStack {
                                    Image(systemName: entry.is_dir ? "folder.fill" : "doc.text")
                                        .foregroundStyle(entry.is_dir ? Color.gdAccent : Color.gdDim)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(entry.name)
                                            .font(.subheadline.monospaced())
                                            .foregroundStyle(Color.gdInk)
                                        Text(entry.is_dir ? entry.mode : "\(CellFormat.byteSize(entry.size)) · \(entry.mode)")
                                            .font(.caption2)
                                            .foregroundStyle(Color.gdDim)
                                    }
                                    Spacer()
                                    if entry.is_dir {
                                        Image(systemName: "chevron.right")
                                            .font(.caption)
                                            .foregroundStyle(Color.gdDim)
                                    }
                                }
                            }
                        }
                    }
                }
            }
            .refreshable { await load() }
        }
        .task { await load() }
        .sheet(item: Binding(
            get: { openedFile.map { FileViewerBox(result: $0) } },
            set: { openedFile = $0?.result }
        )) { box in
            FileViewerSheet(client: client, file: box.result) {
                Task { await load() }
            }
        }
        .alert("New Folder", isPresented: $newDirPrompt) {
            TextField("Folder name", text: $newDirName)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button("Create") {
                let name = newDirName.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !name.isEmpty else { return }
                let full = path.hasSuffix(":") || path.hasSuffix("/") ? path + name : "\(path)/\(name)"
                Task {
                    do {
                        try await client.call("vfs.mkdir", VFSPathParams(path: full))
                        await load()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
            }
            Button("Cancel", role: .cancel) {}
        }
    }

    private func load() async {
        do {
            if path.isEmpty {
                volumes = try await client.call("vfs.volumes", as: [VolumeInfo]?.self) ?? []
                entries = []
            } else {
                let list = try await client.call("vfs.readdir", VFSPathParams(path: path), as: [VFSEntry]?.self) ?? []
                entries = list.sorted {
                    if $0.is_dir != $1.is_dir { return $0.is_dir }
                    return $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending
                }
            }
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func openEntry(_ entry: VFSEntry) {
        if entry.is_dir {
            path = entry.path
            Task { await load() }
            return
        }
        Task {
            do {
                openedFile = try await client.call("vfs.read", VFSPathParams(path: entry.path), as: VFSReadResult.self)
                error = nil
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func parentPath(_ raw: String) -> String {
        var p = raw.trimmingCharacters(in: .whitespaces)
        while p.hasSuffix("/") { p.removeLast() }
        if p.hasSuffix(":") || p.isEmpty { return "" }
        if let i = p.lastIndex(of: "/") { return String(p[..<i]) }
        if let c = p.firstIndex(of: ":") { return String(p[...c]) }
        return ""
    }
}

private struct FileViewerBox: Identifiable {
    var result: VFSReadResult
    var id: String { result.path }
}

private struct FileViewerSheet: View {
    var client: HostIPCClient
    @State var file: VFSReadResult
    var onSaved: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var draft = ""
    @State private var editing = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if let error {
                    Text(error)
                        .font(.caption)
                        .foregroundStyle(Color.gdError)
                        .padding(8)
                }
                if file.is_binary {
                    Text("Binary file (\(CellFormat.byteSize(file.size)))")
                        .foregroundStyle(Color.gdDim)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else if editing {
                    TextEditor(text: $draft)
                        .font(.system(size: 13, design: .monospaced))
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .padding(8)
                } else {
                    ScrollView([.vertical, .horizontal]) {
                        Text(file.text)
                            .font(.system(size: 13, design: .monospaced))
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .topLeading)
                            .padding(12)
                    }
                }
            }
            .navigationTitle((file.path as NSString).lastPathComponent)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close") { dismiss() }
                }
                if file.writable && !file.is_binary && !file.truncated {
                    ToolbarItem(placement: .confirmationAction) {
                        if editing {
                            Button("Save") {
                                Task {
                                    do {
                                        try await client.call("vfs.write", VFSWriteParams(path: file.path, text: draft))
                                        onSaved()
                                        dismiss()
                                    } catch {
                                        self.error = error.localizedDescription
                                    }
                                }
                            }
                        } else {
                            Button("Edit") {
                                draft = file.text
                                editing = true
                            }
                        }
                    }
                }
            }
        }
    }
}
