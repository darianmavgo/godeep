import GoDeepKit
import SwiftUI

struct ShellPage: View {
    var client: HostIPCClient
    @StateObject private var session = ShellSession()
    @State private var line = ""
    @FocusState private var inputFocused: Bool

    var body: some View {
        VStack(spacing: 0) {
            ScrollViewReader { proxy in
                ScrollView {
                    Text(session.transcript.isEmpty ? "godeep shell ready.\n" : session.transcript)
                        .font(.system(size: 13, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .topLeading)
                        .padding(12)
                    Color.clear
                        .frame(height: 1)
                        .id("bottom")
                }
                .background(Color.gdPage)
                .onChange(of: session.transcript) { _, _ in
                    proxy.scrollTo("bottom", anchor: .bottom)
                }
            }

            Divider()

            VStack(spacing: 8) {
                HStack(spacing: 8) {
                    Text("godeep$")
                        .font(.system(size: 13, weight: .semibold, design: .monospaced))
                        .foregroundStyle(Color.gdAccent)
                    TextField("command", text: $line)
                        .font(.system(size: 14, design: .monospaced))
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.send)
                        .focused($inputFocused)
                        .onSubmit {
                            sendLine()
                        }
                    Button {
                        sendLine()
                    } label: {
                        Image(systemName: "arrow.up.circle.fill")
                            .font(.title3)
                    }
                    .disabled(line.trimmingCharacters(in: .whitespaces).isEmpty)
                }

                HStack(spacing: 10) {
                    Button("Tab") { complete() }
                    Button {
                        line = session.history(-1, current: line)
                    } label: {
                        Image(systemName: "chevron.up")
                    }
                    Button {
                        line = session.history(1, current: line)
                    } label: {
                        Image(systemName: "chevron.down")
                    }
                    Button("^C") { session.interrupt() }
                    Spacer()
                    Button("Clear") { session.transcript = "" }
                }
                .font(.caption.monospaced())
                .buttonStyle(.bordered)
                .controlSize(.small)
            }
            .padding(10)
            .background(Color.gdHead)
        }
        .onAppear {
            session.start(client)
        }
    }

    private func sendLine() {
        let cmd = line
        line = ""
        session.send(cmd)
    }

    private func complete() {
        let l = line
        Task {
            guard let r = try? await client.call("tty.complete", CompleteParams(line: l), as: CompleteResult.self),
                  let cands = r.candidates, !cands.isEmpty else { return }
            let start = l.index(l.startIndex, offsetBy: min(max(0, r.start), l.count))
            if cands.count == 1 {
                line = String(l[..<start]) + cands[0] + (cands[0].hasSuffix("/") ? "" : " ")
            } else {
                var prefix = cands[0]
                for c in cands.dropFirst() {
                    while !c.hasPrefix(prefix) { prefix.removeLast() }
                }
                line = String(l[..<start]) + prefix
                session.appendPlain(cands.joined(separator: "  ") + "\n")
            }
        }
    }
}

@MainActor
final class ShellSession: ObservableObject {
    @Published var transcript = ""
    private var stream: IPCStream?
    private var past: [String] = UserDefaults.standard.stringArray(forKey: "ios.shell.history") ?? []
    private var cursor = 0

    func start(_ c: HostIPCClient) {
        guard stream == nil else { return }
        do {
            let st = try c.open("tty.open", ["cols": 80, "rows": 32, "echo": false] as [String: TTYParamValue])
            stream = st
            cursor = past.count
            Task {
                for await ev in st.events {
                    switch ev {
                    case .data(let d):
                        append(String(decoding: d, as: UTF8.self))
                    case .response(let r):
                        if !r.ok { appendPlain("tty.open: \(r.error)\n") }
                    case .closed:
                        appendPlain("\n[shell exited]\n")
                    }
                }
                stream = nil
            }
        } catch {
            appendPlain("tty.open: \(error.localizedDescription)\n")
        }
    }

    func appendPlain(_ s: String) {
        transcript += s
        if transcript.count > 250_000 {
            transcript = String(transcript.suffix(200_000))
        }
    }

    private func append(_ s: String) {
        let clean = TextTable.stripANSI(s)
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\r", with: "")
        appendPlain(clean)
    }

    func send(_ line: String) {
        appendPlain("godeep$ \(line)\n")
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        if !trimmed.isEmpty {
            past.removeAll { $0 == trimmed }
            past.append(trimmed)
            if past.count > 200 { past.removeFirst() }
            UserDefaults.standard.set(past, forKey: "ios.shell.history")
        }
        cursor = past.count
        stream?.write(line + "\n")
    }

    func interrupt() {
        stream?.write(Data([3]))
    }

    func history(_ dir: Int, current: String) -> String {
        guard !past.isEmpty else { return current }
        cursor = max(0, min(past.count, cursor + dir))
        return cursor < past.count ? past[cursor] : ""
    }
}

private enum TTYParamValue: Encodable, ExpressibleByIntegerLiteral, ExpressibleByBooleanLiteral {
    case int(Int), bool(Bool)
    init(integerLiteral v: Int) { self = .int(v) }
    init(booleanLiteral v: Bool) { self = .bool(v) }
    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .int(let i): try c.encode(i)
        case .bool(let b): try c.encode(b)
        }
    }
}
