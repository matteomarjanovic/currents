import SwiftUI
#if os(iOS) && !SKIP
import UIKit
#endif

struct CollectionScreen: View {
    let item: CollectionItem
    var organizing = false
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var sections: [CollectionItem] = []
    @State private var sectionRequestVersion = 0
    @State private var sectionsLoaded = false
    @State private var indexedItemCount: Int?
    @State private var showsLargeTitle = false
    @State private var actionSheet = ""
    @State private var confirmDelete = false
    @State private var busy = false
    @State private var problem: String?
    @State private var targets: [CollectionItem] = []
    @State private var loadingTargets = true

    private var collection: CollectionItem { nav.collectionDetails(for: item) }
    private var ownerDID: String { String(item.uri.split(separator: "/").dropFirst().first ?? "") }
    private var ownsCollection: Bool { session.viewer?.did == ownerDID }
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
        guard let count = indexedItemCount ?? collection.saveCount else { return nil }
        let items = count == 1 ? "1 item" : "\(count) items"
        let sections = sectionCount
        if sections == 0 { return items }
        let sectionLabel = sections == 1 ? "1 section" : "\(sections) sections"
        return "\(items) · \(sectionLabel)"
    }

    private var titledGallery: some View {
        gallery.toolbar {
            ToolbarItem(placement: .principal) {
                VStack(spacing: 2) {
                    Text(item.name).font(.headline).lineLimit(1)
                    if let countSubtitle {
                        Text(countSubtitle).font(.caption2).foregroundStyle(.secondary).lineLimit(1)
                            .accessibilityIdentifier("collectionCompactCounts")
                    }
                }.opacity(showsLargeTitle ? 0.0 : 1.0).accessibilityHidden(showsLargeTitle)
            }
        }
    }

    private var largeHeading: AnyView? {
        #if os(iOS) && !SKIP
        if #available(iOS 18, *) {
            return AnyView(
                VStack(alignment: .leading, spacing: 4) {
                    Text(item.name).font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                        .accessibilityIdentifier("collectionLargeTitle")
                    if let countSubtitle {
                        Text(countSubtitle).font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 8).padding(.bottom, 12)
                .onScrollVisibilityChange(threshold: 0.6) { showsLargeTitle = $0 }
            )
        }
        #endif
        return nil
    }

    private var gallery: some View {
        Gallery(endpoint: "getCollectionSaves", query: [URLQueryItem(name: "collection", value: item.uri)],
                empty: "No saves in this collection yet.", header: largeHeading, collectionSections: visibleSections,
                refreshHeader: { await loadSections(reload: true) },
                updateCollectionCount: { indexedItemCount = $0 },
                organizeCollection: organizing ? collection : nil,
                organizeOptions: organizing ? AnyView(options) : nil, organizing: organizing)
            .background(CurrentsStyle.wash)
            .navigationTitle(item.name).inlineTitle()
    }

    var body: some View {
        titledGallery
            .task(id: item.uri) { await loadSections() }
            .sheet(isPresented: Binding(get: { !actionSheet.isEmpty }, set: { if !$0 { actionSheet = "" } })) {
                NavigationStack {
                    if actionSheet == "Section" {
                        NewCollectionView(items: [], fixedParent: collection) { section in
                            sectionRequestVersion += 1
                            nav.newCollections[section.uri] = section
                            sections.insert(section, at: 0)
                            actionSheet = ""
                        }
                    } else {
                        moveSheet
                    }
                }
                .interactiveDismissDisabled(busy)
                #if os(iOS) && !SKIP
                .presentationDetents([.medium, .large])
                .presentationContentInteraction(.resizes)
                .presentationDragIndicator(.visible)
                #endif
            }
            .alert("Delete \(item.name)?", isPresented: $confirmDelete) {
                Button("Delete", role: .destructive) { deleteCollection() }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text(sectionCount > 0
                    ? "This deletes the collection, its sections, and all saves inside them. This can’t be undone."
                    : "This deletes the collection and all its saves. This can’t be undone.")
            }
            .alert("Collection actions", isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
                Button("OK") { problem = nil }
            } message: { Text(problem ?? "") }
    }

    private var options: some View {
        Menu {
            let handle = item.author?.handle ?? (ownsCollection ? session.viewer?.handle : nil) ?? ""
            let key = String(item.uri.split(separator: "/").last ?? "")
            ShareLink(item: CurrentsAPI.address("/profile/\(handle.isEmpty ? ownerDID : handle)/collection/\(key)")) {
                Label("Share", systemImage: "square.and.arrow.up")
            }
            if ownsCollection {
                let pinned = collection.viewer?.pinned == true
                Button { pin(!pinned) } label: {
                    Label(pinned ? "Unpin" : "Pin", systemImage: pinned ? "pin.slash" : "pin")
                }
                if !isSection {
                    Button { actionSheet = "Section" } label: { Label("Create section", systemImage: "folder.badge.plus") }
                }
                Button { actionSheet = "Move" } label: { Label("Move into", systemImage: "folder") }
                    .disabled(sectionCount > 0)
            }
            Menu {
                Picker("Grid layout", selection: Binding(get: { nav.organizeGridStyle }, set: { style in
                    nav.organizeGridStyle = style
                    if let viewer = session.viewer {
                        UserDefaults.standard.set(style.rawValue, forKey: "organizeGridStyle." + viewer.did)
                    }
                })) {
                    ForEach(OrganizeGridStyle.allCases, id: \.self) { style in
                        Text(style.title).tag(style)
                    }
                }
                #if !SKIP
                .pickerStyle(.inline)
                #endif
            } label: {
                Label("View options", systemImage: "square.grid.3x3")
            }
            if ownsCollection {
                Divider()
                Button(role: .destructive) { confirmDelete = true } label: {
                    Label {
                        Text("Delete collection")
                    } icon: {
                        deleteIcon
                    }
                }
            }
        } label: {
            if busy { ProgressView() }
            else { Image(systemName: "ellipsis") }
        }
        .accessibilityLabel("Collection options")
        .disabled(busy)
    }

    private var deleteIcon: Image {
        #if os(iOS) && !SKIP
        if let symbol = UIImage(systemName: "trash") {
            return Image(uiImage: symbol.withTintColor(.systemRed, renderingMode: .alwaysOriginal))
                .renderingMode(.original)
        }
        #endif
        return Image(systemName: "trash")
    }

    private var moveSheet: some View {
        List {
            if loadingTargets { ProgressView("Loading collections") }
            else {
                if isSection {
                    Button { move(into: "") } label: { Label("My library", systemImage: "books.vertical") }
                }
                ForEach(targets) { target in
                    Button { move(into: target.uri) } label: {
                        HStack(spacing: 12) {
                            CollectionThumbnail(item: target, prefs: session.prefs, size: 36)
                            Text(target.name)
                        }.frame(minHeight: 44)
                    }
                }
                if !isSection && targets.isEmpty { Text("No other collections yet.").foregroundStyle(.secondary) }
            }
        }
        .disabled(busy)
        .navigationTitle("Move into").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { actionSheet = "" }.disabled(busy) }
        }
        .task {
            guard ownsCollection else { return }
            loadingTargets = true
            defer { loadingTargets = false }
            do {
                let items = try await session.api.collections(ownerDID, reload: true)
                try Task.checkCancellation()
                targets = nav.mergeNewCollections(with: items).filter {
                    ($0.parentUri ?? "").isEmpty && $0.uri != item.uri && $0.uri != collection.parentUri
                }.sorted { $0.name.lowercased() < $1.name.lowercased() }
            } catch {
                if !Task.isCancelled {
                    actionSheet = ""
                    problem = session.message(for: error)
                }
            }
        }
    }

    private func pin(_ pinned: Bool) {
        perform {
            try await session.api.setCollectionPinned(item.uri, pinned: pinned)
            nav.changedCollectionPins[item.uri] = pinned
        }
    }

    private func move(into target: String) {
        let source = collection
        guard sectionCount == 0 else { return }
        perform {
            try await session.api.moveCollection(source, into: target, viewerDID: ownerDID)
            nav.changedCollectionParents[item.uri] = target
            nav.newCollections[item.uri] = nav.collectionDetails(for: source)
            actionSheet = ""
        }
    }

    private func deleteCollection() {
        perform {
            try await session.api.deleteCollection(item.uri, viewerDID: ownerDID)
            nav.deletedCollectionURIs.insert(item.uri)
            for section in visibleSections { nav.deletedCollectionURIs.insert(section.uri) }
            dismiss()
        }
    }

    private func perform(_ action: @escaping () async throws -> Void) {
        guard ownsCollection, !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do { try await action() }
            catch {
                actionSheet = ""
                problem = session.message(for: error)
            }
        }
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
