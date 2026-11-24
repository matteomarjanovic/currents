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
    private var paths: [MobileTab: [String]] = [:]
    var path: [String] {
        get { paths[mode] ?? [] }
        set { setPath(newValue, for: mode) }
    }

    func binding(for tab: MobileTab) -> Binding<[String]> {
        Binding(get: { self.paths[tab] ?? [] }, set: { self.setPath($0, for: tab) })
    }

    func setPath(_ next: [String], for tab: MobileTab) {
        for key in paths[tab] ?? [] where !next.contains(key) {
            runs.removeValue(forKey: key)
            collections.removeValue(forKey: key)
            actors.removeValue(forKey: key)
            librarySources.removeValue(forKey: key)
        }
        paths[tab] = next
    }
    var runs: [String: ImageRun] = [:]
    var collections: [String: CollectionItem] = [:]
    var actors: [String: Actor] = [:]
    var librarySources: [String: LibrarySource] = [:]

    func openLibrary(_ source: LibrarySource) {
        let key = UUID().uuidString
        librarySources[key] = source
        path.append(key)
    }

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
    var level = FeedLevel.general
    var hidden: Set<String> = []
    var newCollections: [String: CollectionItem] = [:]

    func mergeNewCollections(with indexed: [CollectionItem]) -> [CollectionItem] {
        for item in indexed where newCollections[item.uri] != nil { newCollections.removeValue(forKey: item.uri) }
        return indexed + Array(newCollections.values)
    }

    private var indexedMemberships: [String: [Save.Membership]] = [:]
    private var pendingMemberships: [String: [Save.Membership]] = [:]
    private(set) var removedSaveURIs: Set<String> = []

    func memberships(for save: Save) -> [Save.Membership] {
        let key = save.content.blobCid ?? save.uri
        let indexed = indexedMemberships[key] ?? save.viewer?.saves ?? []
        return (indexed + (pendingMemberships[key] ?? []))
            .filter { !removedSaveURIs.contains($0.saveUri) }
    }

    func destinations(for save: Save) -> Set<String> {
        Set(memberships(for: save).map { $0.collectionUri })
    }

    func refreshDestinations(_ save: Save) {
        let key = save.content.blobCid ?? save.uri
        let indexed = save.viewer?.saves ?? []
        let indexedURIs = Set(indexed.map { $0.saveUri })
        indexedMemberships[key] = indexed
        pendingMemberships[key] = (pendingMemberships[key] ?? [])
            .filter { !indexedURIs.contains($0.saveUri) && !removedSaveURIs.contains($0.saveUri) }
    }

    func didRemove(saveURI: String) {
        removedSaveURIs.insert(saveURI)
    }

    func didSave(_ save: Save, membership: Save.Membership, viewer: Actor?) {
        let key = save.content.blobCid ?? save.uri
        var pending = pendingMemberships[key] ?? []
        pending.append(membership)
        pendingMemberships[key] = pending
        let uri = membership.collectionUri
        if let viewer { UserDefaults.standard.set(uri, forKey: "lastCollection." + viewer.did) }
        if mode == .explore && !uri.isEmpty { exploreDestination = uri }
    }

    var exploreDestination: String?

    func open(_ save: Save, in images: [Save]) {
        let key = UUID().uuidString
        runs[key] = ImageRun(selected: save, images: images)
        path.append(key)
    }
}

struct MobileStack<Content: View>: View {
    let tab: MobileTab
    @ViewBuilder let content: () -> Content
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session

    var body: some View {
        NavigationStack(path: nav.binding(for: tab)) {
            content()
                #if os(iOS)
                .toolbarBackground(CurrentsStyle.surface.opacity(0.9), for: .tabBar)
                .toolbarBackground(.visible, for: .tabBar)
                #endif
                .navigationDestination(for: String.self) { key in
                if let run = nav.runs[key] { SaveDetail(key: key, run: run) }
                else if let collection = nav.collections[key] { CollectionScreen(item: collection) }
                else if let actor = nav.actors[key] { ActorLibrary(actor: actor) }
                else if let source = nav.librarySources[key], let viewer = session.viewer { LibraryCanvas(viewer: viewer, source: source) }
            }
        }
    }
}

struct ContentView: View {
    @Bindable var nav: MobileNavigation
    @Environment(Session.self) private var session
    @State private var panel = ""
    @State private var feedControlVisible = true
    @State private var choseFeed = false

    @State private var signOutFailed = false
    @AppStorage("appearance") private var appearance = "System"

    var body: some View {
        tabs
        .environment(nav)
        .font(CurrentsStyle.font(16))
        .foregroundStyle(CurrentsStyle.ink)
        .tint(CurrentsStyle.ink)
        .preferredColorScheme(appearance == "Dark" ? .dark : appearance == "Light" ? .light : nil)
        .onChange(of: nav.mode) { _, _ in nav.exploreDestination = nil }
        .alert("Could not sign out", isPresented: $signOutFailed) { Button("OK") {} }
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { panel = "" } })) {
            NavigationStack {
                if panel == "Settings" { AccountView() }
                else if panel == "Notifications" { NotificationsView() }
                else { SignInView().navigationTitle("Log in") }
            }.environment(nav)
        }
        .task(id: session.viewer?.did ?? "") {
            guard session.viewer != nil else { return }
            if let data = try? await session.api.request("/api/feed/preferences"),
               let preference = try? JSONDecoder().decode(DefaultFeed.self, from: data), !choseFeed, !Task.isCancelled {
                nav.level = preference.defaultFeed == "new-worlds" ? .newWorlds : preference.defaultFeed == "general" ? .general : .personal
            }
        }
    }

    private struct DefaultFeed: Decodable { let defaultFeed: String }

    @ViewBuilder private var tabs: some View {
        if #available(iOS 18, macOS 15, *) {
            TabView(selection: $nav.mode) {
                Tab(value: MobileTab.profile) { profile } label: { ProfileTabLabel(actor: session.viewer) }
                Tab("Explore", systemImage: "safari", value: MobileTab.explore) { explore }
                Tab("Organize", systemImage: "folder", value: MobileTab.organize) { organize }
                Tab(value: MobileTab.search, role: .search) { search }
            }
        } else {
            TabView(selection: $nav.mode) {
                profile.tabItem { ProfileTabLabel(actor: session.viewer) }.tag(MobileTab.profile)
                explore.tabItem { Label("Explore", systemImage: "safari") }.tag(MobileTab.explore)
                organize.tabItem { Label("Organize", systemImage: "folder") }.tag(MobileTab.organize)
                search.tabItem { Label("Search", systemImage: "magnifyingglass") }.tag(MobileTab.search)
            }
        }
    }

    private var explore: some View {
        MobileStack(tab: MobileTab.explore) {
            Gallery(endpoint: "getFeed", query: [URLQueryItem(name: "personalized", value: nav.level.value)],
                    empty: "No images in this feed yet.", onScrollDirection: { visible in
                        if feedControlVisible != visible { feedControlVisible = visible }
                    })
                .id(nav.level)
                .onAppear { feedControlVisible = true }
                .navigationTitle("")
                .inlineTitle()
                .toolbar { ToolbarItem(placement: .principal) { feedSelector } }
                #if os(iOS) || SKIP
                .toolbar(feedControlVisible ? Visibility.visible : Visibility.hidden, for: .navigationBar)
                #endif
        }
    }

    @ViewBuilder private var organize: some View {
        if let viewer = session.viewer { LibraryView(viewer: viewer) }
        else { NavigationStack { SignInView().navigationTitle("Organize") } }
    }

    private var profile: some View {
        MobileStack(tab: MobileTab.profile) {
            Group {
                if let actor = session.viewer { ActorLibrary(actor: actor) }
                else { SignInView() }
            }
            .navigationTitle("Profile").inlineTitle()
            .toolbar { ToolbarItemGroup(placement: .primaryAction) { profileActions } }
        }
    }

    private var search: some View {
        MobileStack(tab: MobileTab.search) { SearchPage { panel = "Login" } }
    }

    private var feedSelector: some View {
        Picker("Feed", selection: Binding(get: { nav.level }, set: { level in
            if session.viewer == nil && level != .general { panel = "Login" }
            else { choseFeed = true; nav.level = level }
        })) {
            ForEach(FeedLevel.allCases, id: \.self) { level in Text(level.rawValue).tag(level) }
        }
        .pickerStyle(.segmented)
        .fixedSize(horizontal: true, vertical: false)
        .accessibilityIdentifier("feedTabs")
    }

    @ViewBuilder private var profileActions: some View {
        Button { panel = session.viewer == nil ? "Login" : "Notifications" } label: { Image(systemName: "bell") }
            .accessibilityLabel("Notifications")
        Button { panel = "Settings" } label: { Image(systemName: "gearshape") }.accessibilityLabel("Settings")
        Menu {
            if session.viewer != nil {
                Link("Import from Pinterest", destination: CurrentsAPI.address("/import/pinterest"))
            }
            Link("Blog", destination: CurrentsAPI.address("/blog"))
            Link("Feedback", destination: CurrentsAPI.address("/feedback"))
            if session.viewer != nil {
                Button("Sign out", role: .destructive) {
                    Task {
                        do { try await session.signOut() } catch { signOutFailed = true }
                    }
                }
            }
        } label: { Image(systemName: "ellipsis") }.accessibilityLabel("More profile options")
    }

}
