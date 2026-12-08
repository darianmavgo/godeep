import GoDeepKit
import SwiftUI

struct SettingsPage: View {
    @EnvironmentObject var app: AppModel
    var client: HostIPCClient
    @State private var namespaces: [String] = []
    @State private var error: String?

    var body: some View {
        List {
            Section("Kernel Target") {
                HStack {
                    Label(app.mode.label, systemImage: app.mode.isRemote ? "network" : "cpu")
                    Spacer()
                    Button("Switch…") {
                        app.showingConnectionSheet = true
                    }
                }
                if let t = app.target {
                    LabeledContent("UI Target", value: t.target)
                    if let toolkit = t.fields["ui_toolkit"] {
                        LabeledContent("Toolkit", value: toolkit)
                    }
                }
            }

            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
            }

            Section("godeep.db Namespaces") {
                ForEach(namespaces, id: \.self) { ns in
                    NavigationLink {
                        NamespaceDetailView(client: client, namespace: ns)
                    } label: {
                        Text(ns)
                            .font(.system(size: 14, design: .monospaced))
                    }
                }
            }
        }
        .refreshable { await load() }
        .task { await load() }
    }

    private func load() async {
        do {
            namespaces = try await client.call("settings.namespaces", as: [String]?.self) ?? []
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct NamespaceDetailView: View {
    var client: HostIPCClient
    var namespace: String
    @State private var items: [SettingsItem] = []
    @State private var editing: SettingsItem?
    @State private var error: String?

    var body: some View {
        List {
            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
            }
            ForEach(items, id: \.key) { item in
                Button {
                    editing = item
                } label: {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(item.key)
                            .font(.system(size: 14, weight: .medium, design: .monospaced))
                            .foregroundStyle(Color.gdInk)
                        Text(item.value)
                            .font(.system(size: 12, design: .monospaced))
                            .foregroundStyle(Color.gdDim)
                            .lineLimit(3)
                    }
                }
                .swipeActions(edge: .trailing) {
                    Button("Delete", role: .destructive) {
                        Task {
                            do {
                                try await client.call("settings.delete", SettingsMutateParams(namespace: namespace, key: item.key))
                                await load()
                            } catch {
                                self.error = error.localizedDescription
                            }
                        }
                    }
                }
            }
        }
        .navigationTitle(namespace)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    editing = SettingsItem(namespace: namespace, key: "", value: "\"\"", updated: "")
                } label: {
                    Image(systemName: "plus")
                }
            }
        }
        .refreshable { await load() }
        .task { await load() }
        .sheet(item: Binding(
            get: { editing.map { EditSettingBox(item: $0) } },
            set: { editing = $0?.item }
        )) { box in
            SettingEditorSheet(item: box.item) { updated in
                Task {
                    do {
                        try await client.call("settings.set", SettingsMutateParams(namespace: updated.namespace, key: updated.key, value: updated.value))
                        await load()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
            }
        }
    }

    private func load() async {
        do {
            items = try await client.call("settings.list", NamespaceParams(namespace: namespace), as: [SettingsItem]?.self) ?? []
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct EditSettingBox: Identifiable {
    var item: SettingsItem
    var id: String { item.namespace + "\u{0}" + item.key }
}

private struct SettingEditorSheet: View {
    @State var item: SettingsItem
    var onSave: (SettingsItem) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section("Key") {
                    TextField("key", text: $item.key)
                        .font(.system(size: 14, design: .monospaced))
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
                Section("Value (JSON)") {
                    TextEditor(text: $item.value)
                        .font(.system(size: 13, design: .monospaced))
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .frame(minHeight: 160)
                }
                if !item.updated.isEmpty {
                    Section {
                        LabeledContent("Updated", value: item.updated)
                    }
                }
            }
            .navigationTitle(item.namespace)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        onSave(item)
                        dismiss()
                    }
                    .disabled(item.key.trimmingCharacters(in: .whitespaces).isEmpty)
                }
            }
        }
    }
}
