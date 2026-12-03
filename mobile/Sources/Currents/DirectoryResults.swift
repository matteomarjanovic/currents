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
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var items: [CollectionItem] = []
    @State private var tab = "Collections"
    @State private var loading = true
    @State private var requestVersion = 0
    @State private var problem: String?

    var body: some View {
        VStack(spacing: 12) {
            VStack(spacing: 4) {
                ActorAvatar(actor: actor, size: 64)
                Text(actor.displayName ?? actor.handle).font(.title2).fontWeight(.semibold)
                Text("@\(actor.handle)").foregroundStyle(CurrentsStyle.subtle)
            }
            Picker("Profile content", selection: $tab) {
                Text("Collections").tag("Collections")
                Text("Unsorted").tag("Unsorted")
            }.pickerStyle(.segmented).padding(.horizontal)
            if tab == "Unsorted" {
                Gallery(endpoint: "getUnsortedSaves", query: [URLQueryItem(name: "actor", value: actor.did)], empty: "No unsorted images.")
            } else {
                let roots = items.map { nav.collectionDetails(for: $0) }
                    .filter { ($0.parentUri ?? "").isEmpty && !nav.isCollectionDeleted($0) }
                RefreshableScrollView(refresh: { await load(reload: true) }) {
                    CollectionGrid(items: roots)
                    if loading && roots.isEmpty { ProgressView("Loading collections") }
                    else if let problem {
                        Text(problem)
                        Button("Try again") { Task { await load() } }
                    } else if roots.isEmpty { Text("No collections yet.").foregroundStyle(.secondary) }
                }
            }
        }.task(id: actor.did) { await load() }
    }

    private func load(reload: Bool = false) async {
        requestVersion += 1
        let version = requestVersion
        loading = true
        defer { if requestVersion == version { loading = false } }
        do {
            let indexed = try await session.api.collections(actor.did, reload: reload)
            try Task.checkCancellation()
            guard requestVersion == version else { return }
            items = indexed
            problem = nil
        } catch {
            if !Task.isCancelled && requestVersion == version { problem = session.message(for: error) }
        }
    }
}

struct CollectionGrid: View {
    let items: [CollectionItem]

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 146), spacing: 12)], alignment: .leading, spacing: 20) {
            ForEach(items) { item in CollectionCover(item: item) }
        }.padding(.horizontal, 12)
    }
}

struct CollectionCover: View {
    let item: CollectionItem
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session

    var body: some View {
        Button { nav.openCollection(item) } label: { artwork }
            .buttonStyle(.plain)
            .accessibilityIdentifier("collectionCover")
    }

    private var artwork: some View {
        let prefs = session.prefs
        let previews = (item.previews ?? []).filter { prefs.visibility(labels: $0.labels ?? []) != "hide" }
        return VStack(alignment: .leading, spacing: 4) {
            GeometryReader { geometry in
                let side = (geometry.size.width - 2.0) / 2.0
                VStack(spacing: 2) {
                    ForEach(0..<2, id: \.self) { row in
                        HStack(spacing: 2) {
                            ForEach(0..<2, id: \.self) { col in
                                let index = row * 2 + col
                                CurrentsStyle.muted.frame(width: side, height: side).overlay {
                                    if index < previews.count {
                                        let preview = previews[index]
                                        if prefs.visibility(labels: preview.labels ?? []) == "blur" {
                                            Image(systemName: "eye.slash").foregroundStyle(.secondary)
                                        } else {
                                            AsyncImage(url: ImageContent.url(preview.url, width: 384)) { image in
                                                image.resizable().scaledToFill()
                                            } placeholder: { Color.clear }
                                        }
                                    }
                                }.clipped()
                            }
                        }
                    }
                }
            }.aspectRatio(1, contentMode: .fit).clipShape(RoundedRectangle(cornerRadius: 10))
                .accessibilityHidden(true)
            Text(item.name).font(.headline).lineLimit(2)
            let sections = item.sectionCount ?? 0
            if item.saveCount != nil || sections > 0 {
                let count = item.saveCount ?? 0
                let saves = count == 1 ? "1 save" : "\(count) saves"
                let sectionCount = sections == 1 ? "1 section" : "\(sections) sections"
                Text(sections > 0 ? "\(saves) · \(sectionCount)" : saves)
                    .font(.caption).foregroundStyle(.secondary)
            }
        }.frame(maxWidth: .infinity, alignment: .leading)
    }
}
