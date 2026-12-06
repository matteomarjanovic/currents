import SwiftUI

struct CollectionScreen: View {
    let item: CollectionItem
    var organizing = false
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var sections: [CollectionItem] = []
    @State private var sectionRequestVersion = 0
    @State private var sectionsLoaded = false
    @State private var indexedCollection: CollectionItem?
    @State private var favouriteProblem: String?
    private var favouriteItem: CollectionItem { indexedCollection ?? item }
    private var favourited: Bool { nav.favouriteURI(for: favouriteItem) != nil }
    private var ownsCollection: Bool { session.viewer?.did == ownerDID }
    private var collection: CollectionItem { nav.collectionDetails(for: item) }
    private var ownerDID: String { String(item.uri.split(separator: "/").dropFirst().first ?? "") }
    private var isSection: Bool { !(collection.parentUri ?? "").isEmpty }
    private var sectionCount: Int { sectionsLoaded ? visibleSections.count : max(collection.sectionCount ?? 0, visibleSections.count) }
    private var visibleSections: [CollectionItem] {
        let knownURIs = Set(sections.map { $0.uri })
        let pending = nav.newCollections.values.filter { !knownURIs.contains($0.uri) }
        let children = (sections + Array(pending)).map { nav.collectionDetails(for: $0) }
            .filter { $0.parentUri == item.uri && !nav.isCollectionDeleted($0) }
        return organizing ? nav.libraryOrder(children) : children
    }

    private var countSubtitle: String? {
        guard let count = indexedCollection.map { $0.saveCount ?? 0 } ?? collection.saveCount else { return nil }
        let items = count == 1 ? "1 item" : "\(count) items"
        let sections = sectionCount
        if sections == 0 { return items }
        let sectionLabel = sections == 1 ? "1 section" : "\(sections) sections"
        return "\(items) · \(sectionLabel)"
    }

    @ViewBuilder private func titledGallery(options: AnyView?) -> some View {
        #if os(iOS) && !SKIP
        if #available(iOS 26, *) {
            gallery(options: options)
                .navigationBarTitleDisplayMode(.large)
                .navigationSubtitle(countSubtitle ?? "")
        } else {
            gallery(options: options).navigationBarTitleDisplayMode(.large)
        }
        #else
        gallery(options: options)
        #endif
    }

    private func gallery(options: AnyView?) -> some View {
        Gallery(endpoint: "getCollectionSaves", query: [URLQueryItem(name: "collection", value: item.uri)],
                empty: "No saves in this collection yet.", collectionSections: visibleSections,
                refreshHeader: { await loadSections(reload: true) },
                updateCollection: { updated in
                    indexedCollection = updated
                    nav.reconcileFavourites(with: [updated])
                },
                organizeCollection: organizing ? collection : nil,
                organizeOptions: options, organizing: organizing)
            .background(CurrentsStyle.wash)
            .navigationTitle(collection.name)
    }

    var body: some View {
        Group {
            if organizing {
                CollectionActions(item: item, sectionCount: sectionCount, didDelete: {
                    for section in sections where section.parentUri == item.uri {
                        nav.deletedCollectionURIs.insert(section.uri)
                    }
                    dismiss()
                }) { actions in
                    titledGallery(options: AnyView(Menu { actions } label: { Image(systemName: "ellipsis") }
                        .accessibilityLabel("Collection options")))
                }
            } else {
                titledGallery(options: nil)
            }
        }
        .toolbar {
            if !ownsCollection && session.viewer != nil {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        Task {
                            do { try await nav.toggleFavourite(favouriteItem, session: session) }
                            catch { favouriteProblem = session.message(for: error) }
                        }
                    } label: {
                        #if SKIP
                        Image(systemName: "star.fill")
                            .foregroundStyle(favourited ? Color.yellow : CurrentsStyle.subtle)
                        #else
                        Image(systemName: favourited ? "star.fill" : "star")
                            .foregroundStyle(favourited ? Color.yellow : CurrentsStyle.ink)
                        #endif
                    }
                    .tint(favourited ? Color.yellow : CurrentsStyle.ink)
                    .accessibilityLabel(favourited ? "Remove from favourites" : "Add to favourites")
                    .disabled(nav.changingFavourites.contains(item.uri) || (!favourited && (favouriteItem.cid ?? "").isEmpty))
                }
            }
        }
        .alert("Collection favourites", isPresented: Binding(get: { favouriteProblem != nil }, set: {
            if !$0 { favouriteProblem = nil }
        })) {
            Button("OK") { favouriteProblem = nil }
        } message: { Text(favouriteProblem ?? "") }
        .task(id: item.uri) { await loadSections() }
    }

    private func loadSections(reload: Bool = false) async {
        guard !isSection, !ownerDID.isEmpty else { return }
        sectionRequestVersion += 1
        let version = sectionRequestVersion
        if let indexed = try? await session.api.collections(ownerDID, parent: item.uri, reload: reload),
           !Task.isCancelled, sectionRequestVersion == version {
            sections = nav.mergeNewCollections(with: indexed).filter { $0.parentUri == item.uri }
            sectionsLoaded = true
        }
    }
}
