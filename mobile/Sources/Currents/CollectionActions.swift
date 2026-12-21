import SwiftUI

struct CollectionActions<Content: View>: View {
    let item: CollectionItem
    let sectionCount: Int
    var longPress = false
    var didDelete: () -> Void = {}
    @ViewBuilder let content: (AnyView) -> Content
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var name = ""
    @State private var description = ""
    @State private var editProblem: String?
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

    var body: some View {
        Group {
            if longPress {
                content(AnyView(EmptyView())).contextMenu { menuItems }
            } else {
                content(AnyView(menuItems))
            }
        }
            .sheet(isPresented: Binding(get: { !actionSheet.isEmpty }, set: { if !$0 { actionSheet = "" } })) {
                NavigationStack {
                    if actionSheet == "Section" {
                        NewCollectionView(api: session.api, message: { session.message(for: $0) }, fixedParent: collection) { section in
                            nav.newCollections[section.uri] = section
                            actionSheet = ""
                        }
                    } else if actionSheet == "Edit" {
                        editSheet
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
            .alert("Delete \(collection.name)?", isPresented: $confirmDelete) {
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

    @ViewBuilder private var menuItems: some View {
        let handle = item.author?.handle ?? (ownsCollection ? session.viewer?.handle : nil) ?? ""
        let key = String(item.uri.split(separator: "/").last ?? "")
        if ownsCollection {
            Button {
                name = collection.name
                description = collection.description ?? ""
                editProblem = nil
                actionSheet = "Edit"
            } label: { Label("Edit", systemImage: "pencil") }
        }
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
        if !longPress {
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
                Label("Grid options", systemImage: "square.grid.3x3")
            }
        }
        if ownsCollection {
            Divider()
            Button(role: .destructive) { confirmDelete = true } label: {
                Label {
                    Text("Delete collection")
                } icon: {
                    destructiveMenuSymbol("trash").foregroundStyle(Color.red)
                }
            }
        }
    }

    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var editSheet: some View {
        Form {
            TextField("Name", text: $name)
            TextField("Description", text: $description, axis: .vertical)
            if let editProblem { Text(editProblem) }
        }
        .disabled(busy)
        .navigationTitle(isSection ? "Edit section" : "Edit collection").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                Button("Cancel") { actionSheet = "" }.disabled(busy)
            }
            ToolbarItem(placement: .confirmationAction) {
                Button("Save") { Task { await saveEdits() } }
                    .sheetConfirmationStyle().disabled(busy || trimmedName.isEmpty)
            }
        }
    }

    private func saveEdits() async {
        guard ownsCollection, !busy, !trimmedName.isEmpty else { return }
        busy = true
        editProblem = nil
        defer { busy = false }
        var updated = collection
        updated.name = trimmedName
        updated.description = description.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try await session.api.updateCollection(item.uri, name: updated.name,
                description: updated.description ?? "", viewerDID: ownerDID)
            nav.editedCollections[item.uri] = updated
            actionSheet = ""
        } catch { editProblem = session.message(for: error) }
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
            didDelete()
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

}
