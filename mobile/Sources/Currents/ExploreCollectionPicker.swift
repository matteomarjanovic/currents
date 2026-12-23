import SwiftUI

struct ExploreCollectionPicker: View {
    let viewerDID: String
    let selectedURI: String?
    let onSelect: (CollectionItem) -> Void

    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var source = "My collections"
    @State private var query = ""
    @State private var items: [CollectionItem] = []
    @State private var loading = true
    @State private var problem: String?

    var body: some View {
        VStack(spacing: 0) {
            Picker("Collection source", selection: $source) {
                Text("My collections").tag("My collections")
                Text("Favourites").tag("Favourites")
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)

            List {
                if loading {
                    ProgressView("Loading collections")
                } else if let problem {
                    Text(problem)
                    Button("Try again") { Task { await load(source) } }
                } else if matches.isEmpty {
                    Text(query.isEmpty ? "No collections here yet." : "No matching collections.")
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(matches) { item in
                        Button { onSelect(item) } label: {
                            HStack(spacing: 12) {
                                CollectionThumbnail(item: item, prefs: session.prefs)
                                VStack(alignment: .leading) {
                                    collectionMatch(item.name, query)
                                    if let detail = detail(for: item) {
                                        collectionMatch(detail, query).font(.footnote).foregroundStyle(.secondary)
                                    }
                                }
                                Spacer()
                                if item.uri == selectedURI { Image(systemName: "checkmark").accessibilityHidden(true) }
                            }
                        }
                        .accessibilityAddTraits(item.uri == selectedURI ? AccessibilityTraits.isSelected : [])
                    }
                }
            }
        }
        .navigationTitle("Choose a collection")
        .inlineTitle()
        .searchable(text: $query, prompt: "Search collections")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        .task(id: source) { await load(source) }
    }

    private var matches: [CollectionItem] {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let available = source == "Favourites" ? nav.mergeFavourites(with: items) : items
        return available.filter { item in
            !nav.isCollectionDeleted(item) && (term.isEmpty || item.name.localizedCaseInsensitiveContains(term) ||
                (source == "Favourites" && (detail(for: item) ?? "").localizedCaseInsensitiveContains(term)))
        }
    }

    private func detail(for item: CollectionItem) -> String? {
        if source == "Favourites" { return item.author?.displayName ?? item.author?.handle }
        guard let parentURI = item.parentUri, let parent = items.first(where: { $0.uri == parentURI }) else { return nil }
        return "Section in \(parent.name)"
    }

    private func load(_ requestedSource: String) async {
        loading = true
        problem = nil
        let api = session.api
        do {
            let loaded = requestedSource == "Favourites"
                ? try await api.favouriteCollections(viewerDID)
                : try await api.collections(viewerDID)
            guard !Task.isCancelled, source == requestedSource else { return }
            items = loaded
            if requestedSource == "Favourites" { nav.reconcileFavourites(with: loaded, completeList: true) }
        } catch {
            guard !Task.isCancelled, source == requestedSource else { return }
            problem = session.message(for: error)
        }
        loading = false
    }
}
