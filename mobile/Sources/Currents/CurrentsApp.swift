import SwiftUI

public struct CurrentsRootView: View {
    @State private var session = Session()
    #if os(iOS) && !SKIP
    @Environment(\.scenePhase) private var phase
    #endif
    @State private var navigation = MobileNavigation()

    @State private var incoming = IncomingShare.shared

    public init() {}

    private func mainContent(_ viewer: Actor) -> some View {
        ContentView(nav: navigation).id(viewer.did)
            .sheet(isPresented: $incoming.presented) {
                NavigationStack { SharedImagesView(share: incoming) }
            }
    }

    public var body: some View {
        Group {
            if session.ready {
                if let viewer = session.viewer {
                    #if DEBUG && os(iOS) && targetEnvironment(simulator)
                    if LibraryTestFixture.enabled && ProcessInfo.processInfo.arguments.contains("--test-share") {
                        ShareFixtureView()
                    } else {
                        mainContent(viewer)
                    }
                    #else
                    mainContent(viewer)
                    #endif
                } else if let receipt = session.deletionReceipt {
                    DeletionStatusView(receipt: receipt)
                } else {
                    SignInView()

                }
            } else if let problem = session.problem {
                VStack(spacing: 16) {
                    Text(problem)
                    Button("Try again") { Task { await session.restore() } }
                    Button("Sign out on this device") {
                        do { try session.forget() } catch { session.problem = "Unlock your device and try again." }
                    }
                }.padding()
            } else {
                CenteredProgress(title: "Opening Currents")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(CurrentsStyle.wash.ignoresSafeArea())
        .onChange(of: session.viewer?.did) { previous, _ in
            if previous == nil { navigation.path = [] }
            else { navigation = MobileNavigation() }
        }
        #if os(iOS) && !SKIP
        .task(id: session.viewer?.did) {
            await AppleSubscriptions.observe(session: session)
        }
        .task(id: session.viewer?.did) {
            if session.viewer != nil { await AppleSubscriptions.retryUnfinished(api: session.api) }
        }
        .task(id: phase) {
            guard phase == .active, let viewer = session.viewer else { return }
            #if DEBUG && targetEnvironment(simulator)
            if LibraryTestFixture.enabled { return }
            #endif
            let latest = try? await session.api.moderation()
            guard !Task.isCancelled, session.viewer?.did == viewer.did else { return }
            session.prefs = latest ?? .guest
        }
        #endif
        .environment(session)
        .tint(.primary)
        .task { if !session.ready { await session.restore() } }
    }
}
