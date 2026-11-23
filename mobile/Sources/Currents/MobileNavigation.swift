import SwiftUI
import Observation

enum MobileTab: String {
    case profile = "Profile", explore = "Explore", organize = "Organize", search = "Search"
}

struct ImageRun {
    var selected: Save
    let images: [Save]
}

@MainActor @Observable final class MobileNavigation {
    var path: [String] = []
    var runs: [String: ImageRun] = [:]
    var collections: [String: CollectionItem] = [:]
    var actors: [String: Actor] = [:]

    func openCollection(_ item: CollectionItem) {
        let key = UUID().uuidString
        collections[key] = item
        path.append(key)
    }

    func openProfile(_ actor: Actor) {
        let key = UUID().uuidString
        actors[key] = actor
        path.append(key)
    }
    var mode: MobileTab = .explore
    var search = ""
    var searchType = "images"
    var color = ""
    var level = "0"
    var hidden: Set<String> = []
    var exploreDestination: String?

    func remember(_ uri: String?, viewer: Actor?) {
        guard let viewer else { return }
        UserDefaults.standard.set(uri ?? "", forKey: "lastCollection." + viewer.did)
        if mode == .explore, let uri, !uri.isEmpty { exploreDestination = uri }
    }

    func open(_ save: Save, in images: [Save]) {
        let key = UUID().uuidString
        runs[key] = ImageRun(selected: save, images: images)
        path.append(key)
    }

    func home() {
        path = []
        mode = .explore
    }
}

struct ContentView: View {
    @Bindable var nav: MobileNavigation
    @Environment(Session.self) private var session
    @State private var panel = ""
    @State private var collections: [CollectionItem] = []
    @State private var choseFeed = false
    @State private var notice: String?
    @AppStorage("appearance") private var appearance = "System"

    var body: some View {
        NavigationStack(path: $nav.path) {
            ZStack(alignment: .bottom) {
                CurrentsStyle.wash.ignoresSafeArea()
                switch nav.mode {
                case .explore:
                    Gallery(endpoint: "getFeed", query: [URLQueryItem(name: "personalized", value: nav.level)],
                            empty: "No images in this feed yet.", topInset: 68.0).id(nav.level)
                    VStack { exploreHeader; Spacer() }
                case .profile:
                    VStack(spacing: 0) {
                        profileHeader
                        if let actor = session.viewer { ActorLibrary(actor: actor) }
                        else { SignInView() }
                    }.padding(.bottom, 64)
                case .organize:
                    if let viewer = session.viewer { LibraryView(viewer: viewer) }
                    else { SignInView().padding(.bottom, 64) }
                case .search:
                    SearchPage { panel = "Login" }
                }
                bottomBar.padding(.bottom, 8)
            }
            .mobilePage()
            .navigationDestination(for: String.self) { key in
                if let run = nav.runs[key] { SaveDetail(key: key, run: run) }
                else if let collection = nav.collections[key] { CollectionScreen(item: collection) }
                else if let actor = nav.actors[key] { ActorLibrary(actor: actor) }
            }
        }
        .environment(nav)
        .font(CurrentsStyle.font(16))
        .foregroundStyle(CurrentsStyle.ink)
        .tint(CurrentsStyle.ink)
        .preferredColorScheme(appearance == "Dark" ? .dark : appearance == "Light" ? .light : nil)
        .onChange(of: nav.path) { previous, path in
            for key in previous where !path.contains(key) {
                nav.runs.removeValue(forKey: key)
                nav.collections.removeValue(forKey: key)
                nav.actors.removeValue(forKey: key)
            }
        }
        .onChange(of: nav.mode) { _, _ in nav.exploreDestination = nil }
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { panel = "" } })) {
            NavigationStack {
                if panel == "Upload" { UploadView(items: collections) }
                else if panel == "Collection" { NewCollectionView(items: collections) { item in collections.append(item); panel = "" } }
                else if panel == "Settings" { AccountView() }
                else if panel == "Notifications" { NotificationsView() }
                else { SignInView().navigationTitle("Log in") }
            }.environment(nav)
        }
        .task(id: session.viewer?.did ?? "") {
            guard let actor = session.viewer else { return }
            if let data = try? await session.api.request("/api/feed/preferences"),
               let preference = try? JSONDecoder().decode(DefaultFeed.self, from: data), !choseFeed, !Task.isCancelled {
                nav.level = preference.defaultFeed == "new-worlds" ? "-1" : preference.defaultFeed == "general" ? "0" : "1"
            }
            do { collections = try await session.api.collections(actor.did) }
            catch { if !Task.isCancelled { notice = session.message(for: error) } }
        }
        .alert("Currents", isPresented: Binding(get: { notice != nil }, set: { if !$0 { notice = nil } })) {
            Button("OK") { notice = nil }
        } message: { Text(notice ?? "") }
    }

    private struct DefaultFeed: Decodable { let defaultFeed: String }

    private var exploreHeader: some View {
        PageHeader(home: { nav.home() })
            .overlay(alignment: .trailing) {
                Menu {
                    ForEach(["Personal", "General", "New worlds"], id: \.self) { label in
                        let value = label == "Personal" ? "1" : label == "General" ? "0" : "-1"
                        Button {
                            if session.viewer == nil && value != "0" { panel = "Login" }
                            else { choseFeed = true; nav.level = value }
                        } label: {
                            if nav.level == value { Label(label, systemImage: "checkmark") }
                            else { Text(label) }
                        }
                    }
                } label: {
                    FlowIcon(level: nav.level).frame(width: 48, height: 48)
                        .background(CurrentsStyle.surface.opacity(0.92)).clipShape(Circle())
                }
                .accessibilityLabel("Adjust personalization")
                .accessibilityValue(nav.level == "1" ? "Personal" : nav.level == "0" ? "General" : "New worlds")
                .padding(.trailing, 8)
            }
    }

    private var profileHeader: some View {
        HStack(spacing: 0) {
            Text("Profile").font(CurrentsStyle.font(22, relativeTo: .title2)).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader)
            Spacer()
            Button { panel = session.viewer == nil ? "Login" : "Notifications" } label: { icon("bell") }
                .accessibilityLabel("Notifications")
            Button { panel = "Settings" } label: { icon("gearshape") }.accessibilityLabel("Settings")
            Menu {
                if session.viewer != nil {
                    Link("Import from Pinterest", destination: CurrentsAPI.address("/import/pinterest"))
                }
                Link("Blog", destination: CurrentsAPI.address("/blog"))
                Link("Feedback", destination: CurrentsAPI.address("/feedback"))
                if session.viewer != nil {
                    Button("Sign out", role: .destructive) {
                        Task {
                            do { try await session.signOut() }
                            catch { notice = "Could not clear your session. Try again." }
                        }
                    }
                }
            } label: { icon("ellipsis") }.accessibilityLabel("More profile options")
        }.padding(.leading, 16).padding(.trailing, 8).frame(minHeight: 60)
    }

    private var bottomBar: some View {
        HStack(spacing: 2) {
            tab(.profile, symbol: "person.crop.circle")
            tab(.explore, symbol: "safari")
            tab(.organize, symbol: "folder")
            Menu {
                Button("Create collection") { panel = session.viewer == nil ? "Login" : "Collection" }
                Button("Upload images") { panel = session.viewer == nil ? "Login" : "Upload" }
            } label: { icon("plus") }.accessibilityLabel("Add")
            tab(.search, symbol: "magnifyingglass")
        }
        .buttonStyle(.plain).padding(.horizontal, 6).padding(.vertical, 3)
        #if SKIP
        .background(CurrentsStyle.surface.opacity(0.95))
        #else
        .background(.thinMaterial).background(CurrentsStyle.surface.opacity(0.7))
        #endif
        .clipShape(Capsule()).overlay { Capsule().stroke(CurrentsStyle.subtle.opacity(0.22), lineWidth: 1) }
        .shadow(color: .black.opacity(0.15), radius: 4, y: 2)
    }

    private func tab(_ destination: MobileTab, symbol: String) -> some View {
        Button { nav.mode = destination } label: {
            ZStack {
                Circle().fill(nav.mode == destination ? CurrentsStyle.subtle.opacity(0.16) : Color.clear)
                    .frame(width: 42, height: 42)
                if destination == .profile, let avatar = session.viewer?.avatar, let url = URL(string: avatar) {
                    AsyncImage(url: url) { phase in
                        if let image = phase.image { image.resizable().scaledToFill() }
                        else { Image(systemName: symbol) }
                    }.frame(width: 34, height: 34).clipShape(Circle())
                } else { Image(systemName: symbol).font(.system(size: 21)) }
            }.frame(width: 48, height: 48)
        }
        .accessibilityLabel(destination.rawValue)
        .accessibilityAddTraits(nav.mode == destination ? AccessibilityTraits.isSelected : [])
        .accessibilityIdentifier("nav-" + destination.rawValue)
    }

    private func icon(_ symbol: String) -> some View {
        Image(systemName: symbol).font(.system(size: 21)).frame(width: 48, height: 48)
    }
}
