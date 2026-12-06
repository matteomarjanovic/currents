import SwiftUI
import SkipKit

struct LibraryView: View {
    let viewer: Actor
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var items: [CollectionItem] = []
    @State private var loading = true
    @State private var refreshing = false
    @State private var requestVersion = 0
    @State private var unsortedRevision = 0
    @State private var problem: String?
    @State private var tab = "Collections"
    @State private var action = ""
    @State private var draft = ""
    @State private var query = ""
    @State private var sorting = false
    @State private var sortProblem: String?
    private struct SortPreference: Decodable { let organizeCollectionSort: String? }


    var body: some View {
        MobileStack(tab: MobileTab.organize) {
            Group {
                if tab == "All" {
                    allSaves
                } else {
                    collections
                }
            }
            .navigationTitle("")
            .inlineTitle()
            .toolbar {
                ToolbarItem(placement: .principal) {
                    Picker("Organize content", selection: $tab) {
                        Text("Collections").tag("Collections")
                        Text("All").tag("All")
                    }
                    .pickerStyle(.segmented)
                    .fixedSize(horizontal: true, vertical: false)
                    .accessibilityIdentifier("organizeTabs")
                }
                if tab == "Collections" {
                    ToolbarItem(placement: .primaryAction) {
                        Menu {
                            Picker("Sort by", selection: Binding(get: { nav.collectionSort }, set: { sort in
                                Task { await saveSort(sort) }
                            })) {
                                Text("Alphabetical").tag("name")
                                Text("Recent activity").tag("recent")
                            }
                        } label: {
                            #if SKIP
                            Label("Sort collections", systemImage: "list.bullet")
                            #else
                            Label("Sort collections", systemImage: "arrow.up.arrow.down")
                            #endif
                        }
                        .disabled(sorting)
                    }
                }
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button { action = "Collection" } label: {
                            #if SKIP
                            Label("Create collection", systemImage: "plus.circle.fill")
                            #else
                            Label("Create collection", systemImage: "folder.badge.plus")
                            #endif
                        }
                        Button { action = "Upload" } label: {
                            Label("Upload images", systemImage: "square.and.arrow.up")
                        }
                        Button { action = "Pinterest" } label: {
                            Label("Import from Pinterest", systemImage: "square.and.arrow.down")
                        }
                    } label: { Label("Add", systemImage: "plus") }
                }
            }
        }
        .task(id: viewer.did) { await refresh() }
        .task(id: viewer.did) { await loadSort() }
        .alert("Collection sort", isPresented: Binding(get: { sortProblem != nil }, set: { if !$0 { sortProblem = nil } })) {
            Button("OK") { sortProblem = nil }
        } message: { Text(sortProblem ?? "") }
        .sheet(isPresented: Binding(get: { !action.isEmpty }, set: { if !$0 { action = "" } })) {
            if action == "Upload" {
                NavigationStack { UploadView(items: items) }
            } else if action == "Pinterest" {
                NavigationStack { PinterestImportView(viewerDID: viewer.did) }
                    .onDisappear { Task { await refresh(reload: true) } }
            } else {
                NavigationStack {
                    NewCollectionView(items: items) { item in
                        nav.newCollections[item.uri] = item
                        items.append(item)
                        action = ""
                    }
                }
                #if os(iOS) && !SKIP
                .presentationDetents([.medium, .large])
                .presentationContentInteraction(.resizes)
                .presentationDragIndicator(.visible)
                #endif
            }
        }
    }

    private var allSaves: some View {
        Gallery(endpoint: query.isEmpty ? "getLibrarySaves" : "searchLibrarySaves",
                query: query.isEmpty ? [] : [URLQueryItem(name: "q", value: query)],
                empty: "No saves here yet.", organizing: true)
            .id(query)
            .searchable(text: $draft, prompt: "Search your library")
            .onSubmit(of: .search) { query = draft.trimmingCharacters(in: .whitespacesAndNewlines) }
            .onChange(of: draft) { _, value in if value.isEmpty { query = "" } }
    }

    @ViewBuilder private var collections: some View {
        let roots = nav.libraryOrder(items).filter { ($0.parentUri ?? "").isEmpty }
        Group {
        #if SKIP
        ComposeView { context in
            CollectionBrowserGrid(context, items: roots,
                unsortedTitle: AnyView(unsortedTitle), unsortedRail: AnyView(unsortedRail),
                collectionsTitle: AnyView(LibrarySectionHeading(title: "Collections")),
                footer: AnyView(collectionStatus(empty: roots.isEmpty)),
                refreshing: refreshing, onRefresh: { Task { await refreshCollections() } },
                card: { item in AnyView(CollectionCover(item: item)) })
        }
        #else
        RefreshableScrollView(refresh: refreshCollections) {
            LazyVStack(alignment: .leading, spacing: 12) {
                Section {
                    unsortedRail
                } header: {
                    unsortedTitle
                }
                Section {
                    CollectionGrid(items: roots)
                    collectionStatus(empty: roots.isEmpty)
                } header: {
                    LibrarySectionHeading(title: "Collections")
                }
            }.padding(.bottom, 16)
        }
        #endif
        }
        .background(CurrentsStyle.wash)
        .overlay {
            if loading && roots.isEmpty && !refreshing && problem == nil {
                CenteredProgress(title: "Loading collections")
            }
        }
    }

    private var unsortedTitle: some View {
        LibrarySectionHeading(title: "Unsorted") { nav.openUnsorted(viewer.did) }
    }

    private var unsortedRail: some View {
        Gallery(endpoint: "getUnsortedSaves",
                query: [URLQueryItem(name: "actor", value: viewer.did)],
                empty: "No unsorted images.", horizontal: true, refreshRevision: unsortedRevision, organizing: true)
            .frame(height: 116)
            .accessibilityIdentifier("unsortedRail")
    }

    @ViewBuilder private func collectionStatus(empty: Bool) -> some View {
        if let problem {
            VStack(alignment: .leading, spacing: 8) {
                Text(problem)
                Button("Try again") { Task { await refresh() } }
            }.padding(12)
        } else if empty && !loading {
            Text("No collections yet.").foregroundStyle(.secondary).padding(12)
        }
    }

    private func loadSort() async {
        sorting = true
        defer { sorting = false }
        do {
            let data = try await session.api.request("/api/preferences")
            try Task.checkCancellation()
            nav.collectionSort = try JSONDecoder().decode(SortPreference.self, from: data).organizeCollectionSort ?? "name"
        } catch { if !Task.isCancelled { sortProblem = session.message(for: error) } }
    }

    private func saveSort(_ sort: String) async {
        guard !sorting else { return }
        sorting = true
        defer { sorting = false }
        let previous = nav.collectionSort
        nav.collectionSort = sort
        do {
            let body = try JSONEncoder().encode(["organizeCollectionSort": sort])
            _ = try await session.api.request("/api/preferences", method: "PUT", body: body, type: "application/json")
        } catch {
            nav.collectionSort = previous
            sortProblem = session.message(for: error)
        }
    }

    private func refreshCollections() async {
        guard !refreshing else { return }
        refreshing = true
        defer { refreshing = false }
        unsortedRevision += 1
        await refresh(reload: true)
    }

    private func refresh(reload: Bool = false) async {
        requestVersion += 1
        let version = requestVersion
        loading = true
        defer { if requestVersion == version { loading = false } }
        do {
            let indexed = try await session.api.collections(viewer.did, reload: reload)
            try Task.checkCancellation()
            guard requestVersion == version else { return }
            items = nav.mergeNewCollections(with: indexed)
            problem = nil
        } catch {
            if !Task.isCancelled && requestVersion == version { problem = session.message(for: error) }
        }
    }
}

struct LibrarySectionHeading: View {
    let title: LocalizedStringKey
    var open: (() -> Void)? = nil

    var body: some View {
        Group {
            if let open {
                Button(action: open) {
                    HStack(spacing: 6) {
                        Text(title)
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold))
                            .foregroundStyle(.secondary).accessibilityHidden(true)
                    }.frame(minHeight: 44)
                }.buttonStyle(.plain)
            } else {
                Text(title).padding(.vertical, 8)
            }
        }
        .font(.title2.weight(.semibold))
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12)
        .background(CurrentsStyle.wash)
        .accessibilityAddTraits(.isHeader)
    }
}

struct CollectionSectionRail: View {
    let items: [CollectionItem]

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .top, spacing: 12) {
                ForEach(items) { item in
                    CollectionCover(item: item, thumbnailWidth: 128.0).frame(width: 128)
                }
            }.padding(.horizontal, 12)
        }
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityIdentifier("sectionRail")
    }
}

struct NewCollectionView: View {
    let items: [CollectionItem]
    var saveAfterCreating = false
    var fixedParent: CollectionItem? = nil
    let created: (CollectionItem) -> Void
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var parent = ""
    @State private var busy = false
    @State private var problem: String?

    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        Form {
            TextField("Collection name", text: $name)
                .submitLabel(.done).onSubmit { create() }
            if let fixedParent {
                LabeledContent("Collection", value: fixedParent.name)
            } else {
                Picker("Location", selection: $parent) {
                    Text("My library").tag("")
                    ForEach(items.filter { ($0.parentUri ?? "").isEmpty }) { item in
                        Text(item.name).tag(item.uri)
                    }
                }.accessibilityIdentifier("newCollectionParent")
            }
            if saveAfterCreating {
                Text("The image will be saved to this collection.").font(.footnote).foregroundStyle(.secondary)
            }
            if let problem { Text(problem) }
        }
        .disabled(busy)
        .navigationTitle(fixedParent == nil ? "New collection" : "New section")
        .inlineTitle()
        .toolbar {
            if !saveAfterCreating {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) }
            }
            ToolbarItem(placement: .confirmationAction) {
                Button(busy ? "Creating…" : "Create", action: create)
                    .sheetConfirmationStyle().disabled(trimmedName.isEmpty || busy)
            }
        }
        .interactiveDismissDisabled(busy)
    }

    private func create() {
        let name = trimmedName
        guard !name.isEmpty, !busy else { return }
        busy = true
        problem = nil
        Task {
            defer { busy = false }
            do { created(try await session.api.createCollection(name, parent: fixedParent?.uri ?? parent)) }
            catch { problem = session.message(for: error) }
        }
    }
}

func destinationName(_ item: CollectionItem, among items: [CollectionItem]) -> String {
    if let parent = items.first(where: { $0.uri == item.parentUri }) { return parent.name + " / " + item.name }
    return item.name
}

struct UploadView: View {
    let items: [CollectionItem]
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var file: URL?
    @State private var picking = false
    @State private var remote = ""
    @State private var alt = ""
    @State private var note = ""
    @State private var destination = ""
    @State private var busy = false
    @State private var problem: String?
    @State private var finished = false

    var body: some View {
        Form {
            if finished {
                Label("Image saved", systemImage: "checkmark.circle")
            } else {
                Section("Image") {
                    Button(file == nil ? "Choose a photo" : "Change photo") { picking = true }
                        .withMediaPicker(type: .library, isPresented: $picking, selectedImageURL: $file)
                    if file != nil { Label("Photo selected", systemImage: "photo") }
                    else { TextField("Or paste an image URL", text: $remote).autocorrectionDisabled() }
                }
                Section("Details") {
                    TextField("Image description (alt text)", text: $alt)
                    TextField("Note", text: $note)
                    Picker("Save to", selection: $destination) {
                        Text("Unsorted").tag("")
                        ForEach(items) { item in Text(destinationName(item, among: items)).tag(item.uri) }
                    }
                }
                if let problem { Text(problem) }
            }
        }
        .disabled(busy)
        .navigationTitle("Add an image")
        .inlineTitle()
        .toolbar {
            if !finished {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) }
            }
            ToolbarItem(placement: .confirmationAction) {
                if finished {
                    Button("Done") { dismiss() }.sheetConfirmationStyle()
                } else {
                    Button(busy ? "Saving…" : "Save") { Task { await submit() } }
                        .sheetConfirmationStyle()
                        .disabled(busy || (file == nil && remote.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
                }
            }
        }
        .interactiveDismissDisabled(busy)
    }

    private func submit() async {
        guard !busy else { return }
        let url = remote.trimmingCharacters(in: .whitespacesAndNewlines)
        if file == nil && URL(string: url)?.scheme != "https" {
            problem = "Enter an HTTPS image URL or choose a photo."
            return
        }
        busy = true
        defer { busy = false }
        do {
            try await session.api.upload(file: file, remote: file == nil ? url : "", alt: alt,
                                         note: note, destination: destination)
            finished = true
        } catch { problem = session.message(for: error) }
    }
}
