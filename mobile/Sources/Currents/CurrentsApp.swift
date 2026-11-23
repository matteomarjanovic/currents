import SwiftUI

public struct CurrentsRootView: View {
    @State private var session = Session()
    @State private var navigation = MobileNavigation()

    @State private var incoming = IncomingShare.shared

    public init() {}

    public var body: some View {
        Group {
            if session.ready {
                ContentView(nav: navigation).id(session.viewer?.did ?? "guest")
            } else if let problem = session.problem {
                VStack(spacing: 16) {
                    Text(problem)
                    Button("Try again") { Task { await session.restore() } }
                    Button("Sign out on this device") {
                        do { try session.forget() } catch { session.problem = "Unlock your device and try again." }
                    }
                }.padding()
            } else {
                ProgressView("Opening Currents")
            }
        }
        .sheet(isPresented: $incoming.presented) {
            NavigationStack { SharedImagesView(share: incoming) }
        }
        .onChange(of: session.viewer?.did) { previous, _ in
            if previous == nil { navigation.path = [] }
            else { navigation = MobileNavigation() }
        }
        .environment(session)
        .tint(.primary)
        .task { if !session.ready { await session.restore() } }
    }
}
