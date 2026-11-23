import SwiftUI

struct DirectoryResults: View {
    let query: String
    let type: String
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var collections: [CollectionItem] = []
    @State private var actors: [Actor] = []
    @State private var cursor: String?
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        List {
            Color.clear.frame(height: 52).listRowBackground(Color.clear)
            ForEach(collections) { item in
                Button(item.name) { nav.openCollection(item) }
            }
            ForEach(actors, id: \.did) { actor in
                Button { nav.openProfile(actor) } label: {
                    VStack(alignment: .leading) { Text(actor.displayName ?? actor.handle); Text("@\(actor.handle)").font(.caption) }
                }
            }
            if let error { Text(error) }
            if busy { ProgressView() }
            else if cursor != nil || error != nil { Button("Load results") { Task { await load() } } }
            else if collections.isEmpty && actors.isEmpty { Text("No results.") }
        }.task { if actors.isEmpty && collections.isEmpty { await load() } }
    }

    private struct ActorsPage: Decodable { let actors: [Actor]; let cursor: String? }
    private func load() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            var args = [URLQueryItem(name: "q", value: query)]
            if let cursor { args.append(URLQueryItem(name: "cursor", value: cursor)) }
            let endpoint = type == "users" ? "actor.searchActors" : "feed.searchCollections"
            let data = try await session.api.request("/xrpc/is.currents." + endpoint, query: args)
            if type == "users" {
                let page = try JSONDecoder().decode(ActorsPage.self, from: data)
                actors.append(contentsOf: page.actors); cursor = page.cursor
            } else {
                let page = try JSONDecoder().decode(CollectionsPage.self, from: data)
                collections.append(contentsOf: page.collections); cursor = page.cursor
            }
            error = nil
        } catch { self.error = session.message(for: error) }
    }
}

struct ActorLibrary: View {
    let actor: Actor
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var items: [CollectionItem] = []
    @State private var tab = "Collections"
    @State private var problem: String?
    var body: some View {
        VStack {
            Text(actor.displayName ?? actor.handle).font(.title2).fontWeight(.semibold)
            Text("@\(actor.handle)").foregroundStyle(CurrentsStyle.subtle)
            Picker("Profile", selection: $tab) {
                Text("Collections").tag("Collections")
                Text("Unsorted").tag("Unsorted")
            }.pickerStyle(.segmented).padding(.horizontal)
            if tab == "Unsorted" {
                Gallery(endpoint: "getUnsortedSaves", query: [URLQueryItem(name: "actor", value: actor.did)], empty: "No unsorted images.")
            } else {
                List(items.filter { ($0.parentUri ?? "").isEmpty }) { item in
                    Button(item.name) { nav.openCollection(item) }
                }
                if let problem { Text(problem) }
            }
        }.task {
            do { items = try await session.api.collections(actor.did) }
            catch { problem = session.message(for: error) }
        }
    }
}
