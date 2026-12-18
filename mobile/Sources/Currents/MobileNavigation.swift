import SwiftUI
import Observation

enum MobileTab: String {
    case profile = "Profile", explore = "Explore", organize = "Organize", search = "Search"
}

struct SaveNotice {
    let id = UUID()
    let message: String
    let success: Bool
}

struct ImageRun {
    var selected: Save
    let images: [Save]
    var exploreStyle = false
}

struct FollowListRoute {
    let did: String
    let followers: Bool
}

struct UnsortedRoute {
    let did: String
    let selecting: String?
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
            followLists.removeValue(forKey: key)
            unsortedActors.removeValue(forKey: key)
            similarLibrarySaves.removeValue(forKey: key)
            colorSearches.removeValue(forKey: key)
        }
        paths[tab] = next
    }
    var runs: [String: ImageRun] = [:]
    var collections: [String: CollectionItem] = [:]
    var followLists: [String: FollowListRoute] = [:]
    var actors: [String: Actor] = [:]
    var unsortedActors: [String: UnsortedRoute] = [:]
    var similarLibrarySaves: [String: String] = [:]
    var colorSearches: [String: [URLQueryItem]] = [:]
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

    func openFollowList(_ did: String, followers: Bool) {
        let key = UUID().uuidString
        followLists[key] = FollowListRoute(did: did, followers: followers)
        path.append(key)
    }

    func toggleFollow(_ did: String, existing: String, session: Session) async throws {
        guard let viewer = session.viewer, viewer.did != did,
              !changingActivityFollows.contains(did) else { return }
        changingActivityFollows.insert(did)
        defer { changingActivityFollows.remove(did) }
        let record: String
        if existing.isEmpty { record = try await session.api.follow(did) }
        else {
            try await session.api.unfollow(existing, viewerDID: viewer.did)
            record = ""
        }
        if session.viewer?.did == viewer.did { activityFollowEdits[did] = record }
    }

    func toggleFavourite(_ item: CollectionItem, session: Session) async throws {
        guard let viewer = session.viewer, !changingFavourites.contains(item.uri) else { return }
        changingFavourites.insert(item.uri)
        defer { changingFavourites.remove(item.uri) }
        let favourite: String?
        if let existing = favouriteURI(for: item) {
            try await session.api.removeFavourite(existing, viewerDID: viewer.did)
            favourite = nil
        } else {
            favourite = try await session.api.addFavourite(item)
        }
        guard session.viewer?.did == viewer.did else { return }
        var edited = item
        edited.viewer = CollectionItem.Viewer(pinned: item.viewer?.pinned, favourite: favourite)
        editedFavourites[item.uri] = edited
    }

    func openUnsorted(_ did: String, selecting: String? = nil) {
        let key = UUID().uuidString
        unsortedActors[key] = UnsortedRoute(did: did, selecting: selecting)
        path.append(key)
    }

    func openSimilarInLibrary(_ save: Save) {
        let key = UUID().uuidString
        similarLibrarySaves[key] = save.uri
        path.append(key)
    }

    func openColorResults(_ color: String, inLibrary: Bool) {
        let key = UUID().uuidString
        var query = [URLQueryItem(name: "color", value: color)]
        if inLibrary { query.append(URLQueryItem(name: "library", value: "true")) }
        colorSearches[key] = query
        path.append(key)
    }
    var blockRevision = 0

    func blocksChanged() {
        for tab in [MobileTab.profile, MobileTab.organize, MobileTab.search, MobileTab.explore] {
            setPath([], for: tab)
        }
        editedFavourites = [:]
        activityFollowEdits = [:]
        blockRevision += 1
    }

    var mode: MobileTab = .explore

    var librarySearchScope: LibrarySearchScope {
        let stack = paths[.organize] ?? []
        guard let index = stack.lastIndex(of: "librarySearch"), index > 0 else { return .library }
        let key = stack[index - 1]
        if let item = collections[key] {
            let collection = collectionDetails(for: item)
            return LibrarySearchScope(uri: collection.uri, name: collection.name,
                sectionURIs: (collection.parentUri ?? "").isEmpty ? nil : [])
        }
        if unsortedActors[key] != nil { return LibrarySearchScope(uri: "", name: "Unsorted") }
        return .library
    }

    var level = FeedLevel.general
    var organizeGridStyle = OrganizeGridStyle.square
    var activityFollowEdits: [String: String] = [:]
    var changingActivityFollows: Set<String> = []
    var hidden: Set<String> = []
    var newCollections: [String: CollectionItem] = [:]
    var editedCollections: [String: CollectionItem] = [:]
    var changedCollectionParents: [String: String] = [:]
    var changedCollectionPins: [String: Bool] = [:]
    var deletedCollectionURIs: Set<String> = []
    // Keep confirmed changes visible while the index catches up with the user's repository.
    var editedFavourites: [String: CollectionItem] = [:]
    var changingFavourites: Set<String> = []

    func favouriteURI(for item: CollectionItem) -> String? {
        if let edited = editedFavourites[item.uri] { return edited.viewer?.favourite }
        return item.viewer?.favourite
    }

    func reconcileFavourites(with indexed: [CollectionItem], completeList: Bool = false) {
        let confirmed = editedFavourites.keys.filter { uri in
            guard !changingFavourites.contains(uri) else { return false }
            let item = indexed.first { $0.uri == uri }
            return (completeList || item != nil) && item?.viewer?.favourite == editedFavourites[uri]?.viewer?.favourite
        }
        for uri in confirmed { editedFavourites.removeValue(forKey: uri) }
    }

    func mergeFavourites(with indexed: [CollectionItem]) -> [CollectionItem] {
        let indexedURIs = Set(indexed.map { $0.uri })
        let visible = indexed.filter { item in
            guard let edited = editedFavourites[item.uri] else { return true }
            return edited.viewer?.favourite != nil
        }
        let added = editedFavourites.values.filter { $0.viewer?.favourite != nil && !indexedURIs.contains($0.uri) }
        return Array(added) + visible
    }

    func mergeNewCollections(with indexed: [CollectionItem]) -> [CollectionItem] {
        for item in indexed {
            if let edited = editedCollections[item.uri], item.name == edited.name,
               (item.description ?? "") == (edited.description ?? "") {
                editedCollections.removeValue(forKey: item.uri)
            }
            if let pending = newCollections[item.uri], (item.parentUri ?? "") == (pending.parentUri ?? "") {
                newCollections.removeValue(forKey: item.uri)
            }
        }
        let indexedURIs = Set(indexed.map { $0.uri })
        let pending = newCollections.values.filter { !indexedURIs.contains($0.uri) }
        return (indexed + Array(pending)).map { collectionDetails(for: $0) }
            .filter { !isCollectionDeleted($0) }
    }

    func collectionDetails(for item: CollectionItem) -> CollectionItem {
        var current = item
        if let edited = editedCollections[item.uri] {
            current.name = edited.name
            current.description = edited.description
        }
        if let parent = changedCollectionParents[item.uri] { current.parentUri = parent.isEmpty ? nil : parent }
        if let pinned = changedCollectionPins[item.uri] {
            current.viewer = CollectionItem.Viewer(pinned: pinned, favourite: item.viewer?.favourite)
        }
        return current
    }

    func isCollectionDeleted(_ item: CollectionItem) -> Bool {
        deletedCollectionURIs.contains(item.uri) || deletedCollectionURIs.contains(item.parentUri ?? "")
    }

    var collectionSort = "name"

    func libraryOrder(_ items: [CollectionItem]) -> [CollectionItem] {
        let visible = items.map { collectionDetails(for: $0) }.filter { !isCollectionDeleted($0) }
        return visible.sorted { first, second in
            let firstPinned = first.viewer?.pinned == true
            let secondPinned = second.viewer?.pinned == true
            if firstPinned != secondPinned { return firstPinned }
            if collectionSort == "recent" {
                let firstActivity = first.lastSavedAt ?? first.createdAt ?? ""
                let secondActivity = second.lastSavedAt ?? second.createdAt ?? ""
                if firstActivity != secondActivity { return firstActivity > secondActivity }
            }
            return first.name.lowercased() < second.name.lowercased()
        }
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

    var saveNotice: SaveNotice?
    var savesInFlight: Set<String> = []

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

    func open(_ save: Save, in images: [Save], exploreStyle: Bool = false) {
        let key = UUID().uuidString
        runs[key] = ImageRun(selected: save, images: images, exploreStyle: exploreStyle)
        path.append(key)
    }
}

struct MobileStack<Content: View>: View {
    let tab: MobileTab
    @ViewBuilder let content: () -> Content
    @Environment(MobileNavigation.self) private var nav

    var body: some View {
        NavigationStack(path: nav.binding(for: tab)) {
            content()
                .navigationDestination(for: String.self) { key in
                if key == "settings", tab == .profile { SettingsView() }
                else if key == "librarySearch", tab == .organize { SearchPage(library: nav.librarySearchScope) }
                else if let run = nav.runs[key] { SaveDetail(key: key, run: run, organizing: tab == .organize && !run.exploreStyle) }
                else if let collection = nav.collections[key] { CollectionScreen(item: collection, organizing: tab == .organize) }
                else if let actor = nav.actors[key] { ActorLibrary(actor: actor) }
                else if let list = nav.followLists[key] { ActorFollowList(route: list) }
                else if let unsorted = nav.unsortedActors[key] {
                    Gallery(endpoint: "getUnsortedSaves", query: [URLQueryItem(name: "actor", value: unsorted.did)],
                            empty: "No unsorted images.", organizing: tab == .organize, initialSelection: unsorted.selecting)
                        .navigationTitle("Unsorted").inlineTitle()
                } else if let uri = nav.similarLibrarySaves[key] {
                    Gallery(endpoint: "findSimilarInLibrary", query: [URLQueryItem(name: "uri", value: uri)],
                            empty: "No similar images in your library.", organizing: true)
                        .navigationTitle("Similar in library").inlineTitle()
                } else if let query = nav.colorSearches[key] {
                    Gallery(endpoint: "searchSavesByColor", query: query, empty: "No matching images.")
                        .navigationTitle("Color search").inlineTitle()
                }
            }
        }
    }
}

struct ContentView: View {
    @Bindable var nav: MobileNavigation
    @Environment(Session.self) private var session
    @State private var panel = ""
    @State private var choseFeed = false
    @State private var feedCollection: CollectionItem?
    @State private var feedCollectionProblem: String?

    @State private var confirmingSignOut = false
    @State private var signOutFailed = false

    var body: some View {
        tabs
        .id(nav.blockRevision)
        .environment(nav)
        .font(CurrentsStyle.font(16))
        .foregroundStyle(CurrentsStyle.ink)
        .tint(CurrentsStyle.ink)
        .overlay(alignment: .top) {
            if let notice = nav.saveNotice {
                Label(notice.message, systemImage: notice.success ? "checkmark.circle.fill" : "exclamationmark.circle")
                    .font(.subheadline.weight(.semibold))
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .background(CurrentsStyle.surface.clipShape(Capsule()))
                    .shadow(color: .black.opacity(0.13), radius: 8, y: 3)
                    .padding(.horizontal, 12)
                    .padding(.top, 8)
                    .allowsHitTesting(false)
            }
        }
        .task(id: nav.saveNotice?.id.uuidString ?? "") {
            guard let notice = nav.saveNotice else { return }
            do {
                try await Task.sleep(nanoseconds: 3_000_000_000)
                if nav.saveNotice?.id == notice.id { nav.saveNotice = nil }
            } catch {}
        }
        .onChange(of: nav.mode) { _, _ in nav.exploreDestination = nil }
        .onChange(of: nav.deletedCollectionURIs) { _, _ in
            if let feedCollection, nav.isCollectionDeleted(feedCollection) {
                self.feedCollection = nil
            }
            if let viewer = session.viewer, let uri = rememberedFeedCollectionURI, nav.deletedCollectionURIs.contains(uri) {
                UserDefaults.standard.removeObject(forKey: "exploreFeedCollection." + viewer.did)
            }
        }
        .alert("Could not sign out", isPresented: $signOutFailed) { Button("OK") {} }
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { panel = "" } })) {
            NavigationStack {
                if panel == "Collection feed", let viewer = session.viewer {
                    ExploreCollectionPicker(viewerDID: viewer.did, selectedURI: feedCollection?.uri) { collection in
                        UserDefaults.standard.set(collection.uri, forKey: "exploreFeedCollection." + viewer.did)
                        feedCollection = collection
                        panel = ""
                    }
                } else if panel == "Edit profile", let viewer = session.viewer {
                    ProfileEditor(viewerDID: viewer.did)
                } else if panel == "Notifications" { NotificationsView() }
                else { SignInView().navigationTitle("Log in") }
            }.environment(nav)
        }
        .task(id: session.viewer?.did ?? "") {
            guard let viewer = session.viewer else { return }
            let gridStyle = UserDefaults.standard.string(forKey: "organizeGridStyle." + viewer.did)
            nav.organizeGridStyle = gridStyle.flatMap { OrganizeGridStyle(rawValue: $0) } ?? .square
            if let data = try? await session.api.request("/api/feed/preferences"),
               let preference = try? JSONDecoder().decode(DefaultFeed.self, from: data), !choseFeed, !Task.isCancelled {
                nav.level = preference.defaultFeed == "general" ? .general : .personal
            }
        }
    }

    private struct DefaultFeed: Decodable { let defaultFeed: String }

    @ViewBuilder private var tabs: some View {
        if #available(iOS 18, macOS 15, *) {
            TabView(selection: $nav.mode) {
                Tab("Explore", systemImage: "safari", value: MobileTab.explore) { explore }
                Tab("Organize", systemImage: "folder", value: MobileTab.organize) { organize }
                Tab(value: MobileTab.profile) { profile } label: { ProfileTabLabel(actor: session.viewer) }
                Tab("Search", systemImage: "magnifyingglass", value: MobileTab.search) { search }
            }
        } else {
            TabView(selection: $nav.mode) {
                explore.tabItem { Label("Explore", systemImage: "safari") }.tag(MobileTab.explore)
                organize.tabItem { Label("Organize", systemImage: "folder") }.tag(MobileTab.organize)
                profile.tabItem { ProfileTabLabel(actor: session.viewer) }.tag(MobileTab.profile)
                search.tabItem { Label("Search", systemImage: "magnifyingglass") }.tag(MobileTab.search)
            }
        }
    }

    private var explore: some View {
        MobileStack(tab: MobileTab.explore) {
            exploreContent
                .navigationTitle("")
                .inlineTitle()
                .toolbar { ToolbarItem(placement: .principal) { feedSelector } }
        }
    }

    private var exploreFeedKey: String {
        nav.level == .collection ? feedCollection?.uri ?? "Collection" : nav.level.rawValue
    }

    private var rememberedFeedCollectionURI: String? {
        guard let viewer = session.viewer else { return nil }
        return UserDefaults.standard.string(forKey: "exploreFeedCollection." + viewer.did)
    }

    @ViewBuilder private var exploreContent: some View {
        let feed = exploreFeed.id(exploreFeedKey)
        if nav.level == .collection, let collection = feedCollection {
            #if SKIP
            VStack(spacing: 0) {
                feed
                chooseFeedCollection(collection)
                    .background(CurrentsStyle.surface)
                    .clipShape(Capsule())
                    .padding(8)
            }
            #else
            if #available(iOS 26, macOS 26, *) {
                feed.safeAreaBar(edge: .bottom, spacing: 0) {
                    chooseFeedCollection(collection)
                        .buttonStyle(.plain)
                        .glassEffect(.regular.interactive())
                        .padding(.horizontal, 12)
                        .padding(.bottom, 6)
                }
            } else {
                feed.safeAreaInset(edge: .bottom, spacing: 0) {
                    chooseFeedCollection(collection)
                        .background(.regularMaterial, in: Capsule())
                        .padding(.horizontal, 12)
                        .padding(.bottom, 6)
                }
            }
            #endif
        } else {
            feed
        }
    }

    @ViewBuilder private var exploreFeed: some View {
        if nav.level == .collection {
            if let collection = feedCollection {
                Gallery(endpoint: "getFeed",
                        query: [URLQueryItem(name: "collection", value: collection.uri),
                                URLQueryItem(name: "excludeSaved", value: "true")],
                        empty: "No related images yet. Try a collection with more images.")
            } else if let uri = rememberedFeedCollectionURI {
                VStack(spacing: 12) {
                    if let feedCollectionProblem {
                        Text(feedCollectionProblem).multilineTextAlignment(.center)
                        Button("Try again") { Task { await restoreFeedCollection(uri) } }
                        chooseFeedCollection()
                    } else {
                        ProgressView("Opening collection feed")
                    }
                }
                .padding(.horizontal, 16)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .task(id: uri) { await restoreFeedCollection(uri) }
            } else {
                chooseFeedCollection()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        } else {
            Gallery(endpoint: "getFeed",
                    query: [URLQueryItem(name: "personalized", value: nav.level == .personal ? "1" : "0")],
                    empty: "No images in this feed yet.")
        }
    }

    private func restoreFeedCollection(_ uri: String) async {
        guard let did = session.viewer?.did else { return }
        feedCollectionProblem = nil
        do {
            let page = try await session.api.page("getCollectionSaves",
                query: [URLQueryItem(name: "collection", value: uri)], cursor: nil, limit: 1)
            try Task.checkCancellation()
            guard session.viewer?.did == did, nav.level == .collection, feedCollection == nil else { return }
            guard let collection = page.collection else {
                throw AppProblem(message: "This collection is no longer available.")
            }
            feedCollection = collection
        } catch {
            guard !Task.isCancelled, session.viewer?.did == did, nav.level == .collection, feedCollection == nil else { return }
            feedCollectionProblem = session.message(for: error)
        }
    }

    private func chooseFeedCollection(_ collection: CollectionItem? = nil) -> some View {
        let title = collection?.name ?? "Choose a collection"
        return Button {
            panel = "Collection feed"
        } label: {
            HStack(spacing: 6) {
                if let collection {
                    CollectionThumbnail(item: collection, prefs: session.prefs, size: 28)
                }
                Text(title).lineLimit(1)
                Image(systemName: collection == nil ? "chevron.down" : "chevron.up").font(.footnote)
            }
            .padding(.horizontal, collection == nil ? 12.0 : 8.0)
            .frame(minHeight: 44)
            #if !SKIP
            .contentShape(Rectangle())
            #endif
        }
        .accessibilityLabel("Choose feed collection")
        .accessibilityValue(title)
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
            .toolbar { ToolbarItemGroup(placement: .primaryAction) { profileActions } }
        }
    }

    private var search: some View {
        MobileStack(tab: MobileTab.search) { SearchPage { panel = "Login" } }
    }

    private var feedSelector: some View {
        Picker("Feed", selection: Binding(get: { nav.level }, set: { level in
            if session.viewer == nil && level != .general { panel = "Login" }
            else {
                choseFeed = true
                nav.level = level
                if level == .collection && feedCollection == nil && rememberedFeedCollectionURI == nil {
                    panel = "Collection feed"
                }
            }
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
        Button { nav.path.append("settings") } label: {
            Image(systemName: "gearshape")
        }.accessibilityLabel("Settings")
        Menu {
            if session.viewer != nil {
                Button { panel = "Edit profile" } label: { Label("Edit profile", systemImage: "pencil") }
            }
            Link(destination: CurrentsAPI.address("/blog")) {
                #if SKIP
                Label("Blog", systemImage: "list.bullet")
                #else
                Label("Blog", systemImage: "newspaper")
                #endif
            }
            Link(destination: CurrentsAPI.address("/feedback")) {
                Label("Feedback", systemImage: "message")
            }
            if session.viewer != nil {
                Button(role: .destructive) {
                    confirmingSignOut = true
                } label: {
                    Label {
                        Text("Sign out")
                    } icon: {
                        destructiveMenuSymbol("arrow.forward.square").foregroundStyle(Color.red)
                    }
                }
            }
        } label: { Image(systemName: "ellipsis") }.accessibilityLabel("More profile options")
        .confirmationDialog("Sign out of Currents?", isPresented: $confirmingSignOut, titleVisibility: .visible) {
            Button("Sign out", role: .destructive) {
                Task {
                    do { try await session.signOut() } catch { signOutFailed = true }
                }
            }
            Button("Cancel", role: .cancel) {}
        }
    }

}
