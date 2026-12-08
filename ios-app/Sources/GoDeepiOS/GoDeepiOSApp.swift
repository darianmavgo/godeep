import SwiftUI

@main
struct GoDeepiOSApp: App {
    @StateObject private var app = AppModel()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(app)
                .task {
                    await app.connectIfNeeded()
                }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active {
                Task { await app.refreshOnForeground() }
            }
        }
    }
}
