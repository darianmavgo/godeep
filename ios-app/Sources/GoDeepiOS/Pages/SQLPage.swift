import GoDeepKit
import SwiftUI

struct SQLPage: View {
    var client: HostIPCClient
    @AppStorage("ios.sql.db") private var dbPath = ""
    @AppStorage("ios.sql.query") private var query = "SELECT ns, count(*) AS keys, max(updated) AS last_updated FROM settings GROUP BY ns ORDER BY keys DESC"
    @State private var mode = 0
    @State private var tables: [SQLTableInfo] = []
    @State private var selectedTable: String?
    @State private var result: SQLQueryResult?
    @State private var error: String?

    var body: some View {
        VStack(spacing: 0) {
            VStack(spacing: 8) {
                HStack(spacing: 8) {
                    TextField("GODEEPDATA:godeep/godeep.db", text: $dbPath)
                        .font(.system(size: 12, design: .monospaced))
                        .textFieldStyle(.roundedBorder)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .onSubmit { Task { await loadTables() } }
                    Button {
                        Task { await loadTables() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                }
                Picker("View", selection: $mode) {
                    Text("Tables").tag(0)
                    Text("Query").tag(1)
                }
                .pickerStyle(.segmented)
            }
            .padding(10)
            .background(Color.gdHead)

            Divider()

            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
            }

            if mode == 0 {
                tablesView
            } else {
                queryView
            }
        }
        .task { await loadTables() }
    }

    private var tablesView: some View {
        List {
            ForEach(["table", "view"], id: \.self) { kind in
                let subset = tables.filter { $0.kind == kind }
                if !subset.isEmpty {
                    Section(kind == "table" ? "Tables" : "Views") {
                        ForEach(subset, id: \.name) { table in
                            NavigationLink {
                                SQLTableDetailView(client: client, dbPath: dbPath, table: table)
                            } label: {
                                HStack {
                                    Image(systemName: kind == "table" ? "tablecells" : "eye")
                                        .foregroundStyle(Color.gdDim)
                                    Text(table.name)
                                        .font(.subheadline.monospaced())
                                    Spacer()
                                    Pill(text: "\(table.columns?.count ?? 0) cols")
                                }
                            }
                        }
                    }
                }
            }
        }
        .refreshable { await loadTables() }
    }

    private var queryView: some View {
        VStack(spacing: 0) {
            TextEditor(text: $query)
                .font(.system(size: 13, design: .monospaced))
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .frame(height: 120)
                .padding(8)
            HStack {
                if let r = result {
                    Pill(text: "\(r.row_count) rows")
                    TimingBadge(ms: r.elapsed_ms)
                    if r.truncated { Pill(text: "truncated", tint: .gdWarn) }
                }
                Spacer()
                Button("Run") {
                    Task { await runQuery() }
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
            }
            .padding(.horizontal, 12)
            .padding(.bottom, 8)
            Divider()
            if let r = result {
                SQLResultGrid(columns: r.columns ?? [], rows: r.rows ?? [])
            } else {
                Spacer()
            }
        }
    }

    private func loadTables() async {
        do {
            tables = try await client.call("sql.tables", SQLTablesParams(dbPath: dbPath), as: [SQLTableInfo]?.self) ?? []
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func runQuery() async {
        do {
            result = try await client.call("sql.query", SQLQueryParams(dbPath: dbPath, sql: query, limit: 500), as: SQLQueryResult.self)
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct SQLTableDetailView: View {
    var client: HostIPCClient
    var dbPath: String
    var table: SQLTableInfo
    @State private var result: SQLQueryResult?
    @State private var error: String?

    var body: some View {
        VStack(spacing: 0) {
            if let error {
                Text(error)
                    .font(.caption)
                    .foregroundStyle(Color.gdError)
                    .padding(8)
            }
            if let r = result {
                HStack {
                    Pill(text: "\(r.row_count) rows")
                    TimingBadge(ms: r.elapsed_ms)
                    if r.truncated { Pill(text: "truncated", tint: .gdWarn) }
                    Spacer()
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(Color.gdHead)
                Divider()
                SQLResultGrid(columns: r.columns ?? [], rows: r.rows ?? [])
            } else {
                ProgressView("Loading \(table.name)…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .navigationTitle(table.name)
        .navigationBarTitleDisplayMode(.inline)
        .task { await loadRows() }
    }

    private func loadRows() async {
        let escaped = table.name.replacingOccurrences(of: "\"", with: "\"\"")
        let sql = "SELECT * FROM \"\(escaped)\" LIMIT 500"
        do {
            result = try await client.call("sql.query", SQLQueryParams(dbPath: dbPath, sql: sql, limit: 500), as: SQLQueryResult.self)
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }
}

private struct SQLResultGrid: View {
    var columns: [String]
    var rows: [[String]]

    var body: some View {
        ScrollView([.horizontal, .vertical]) {
            LazyVStack(alignment: .leading, spacing: 0) {
                HStack(spacing: 0) {
                    ForEach(Array(columns.enumerated()), id: \.offset) { _, col in
                        Text(col)
                            .font(.system(size: 12, weight: .semibold, design: .monospaced))
                            .frame(width: 150, alignment: .leading)
                            .padding(.horizontal, 8)
                            .padding(.vertical, 6)
                    }
                }
                .background(Color.gdHead)
                Divider()
                ForEach(Array(rows.enumerated()), id: \.offset) { rIdx, row in
                    HStack(spacing: 0) {
                        ForEach(0..<columns.count, id: \.self) { cIdx in
                            let val = cIdx < row.count ? row[cIdx] : ""
                            Text(val)
                                .font(.system(size: 12, design: .monospaced))
                                .lineLimit(2)
                                .frame(width: 150, alignment: .leading)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 6)
                        }
                    }
                    .background(rIdx.isMultiple(of: 2) ? Color.gdPage : Color.gdGround.opacity(0.4))
                    Divider()
                }
            }
        }
    }
}
