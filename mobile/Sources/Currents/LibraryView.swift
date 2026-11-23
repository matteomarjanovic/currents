import SwiftUI
import SkipKit

struct LibrarySource: Hashable {
    let id: String
    let name: String
    static let all = LibrarySource(id: "", name: "All saves")
    static let unsorted = LibrarySource(id: "unsorted", name: "Unsorted")
}

struct LibraryView: View {
    let viewer: Actor
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var items: [CollectionItem] = []
    @State private var problem: String?
    @State private var selection: LibrarySource?
    @State private var action = ""
    #if !SKIP
    @State private var columns = NavigationSplitViewVisibility.all
    @State private var compactColumn = NavigationSplitViewColumn.sidebar
    #endif

    var body: some View {
        Group {
            #if SKIP
            MobileStack(tab: MobileTab.organize) { sources }
            #else
            NavigationSplitView(columnVisibility: $columns, preferredCompactColumn: $compactColumn) {
                sources
            } detail: {
                MobileStack(tab: MobileTab.organize) { LibraryCanvas(viewer: viewer, source: selection ?? .all) }
            }
            .navigationSplitViewStyle(.balanced)
            .onChange(of: selection) { _, _ in nav.setPath([], for: .organize) }
            #endif
        }
        .task(id: viewer.did) { await refresh() }
        .sheet(isPresented: Binding(get: { !action.isEmpty }, set: { if !$0 { action = "" } })) {
            NavigationStack {
                if action == "Upload" { UploadView(items: items) }
                else {
                    NewCollectionView(items: items) { item in
                        nav.newCollections[item.uri] = item
                        items.append(item)
                        action = ""
                    }
                }
            }
        }
    }

    private var sources: some View {
        Group {
            #if SKIP
            List { sourceRows }
            #else
            List(selection: $selection) { sourceRows }
            #endif
        }
        .navigationTitle("Organize")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    Button("Create collection") { action = "Collection" }
                    Button("Upload images") { action = "Upload" }
                } label: { Label("Add", systemImage: "plus") }
            }
        }
        .refreshable { await refresh() }
    }

    @ViewBuilder private var sourceRows: some View {
        Section("My library") {
            row(.all, icon: "photo.on.rectangle")
            row(.unsorted, icon: "tray")
        }
        Section("Collections") {
            ForEach(items.filter { ($0.parentUri ?? "").isEmpty }) { item in
                row(LibrarySource(id: item.uri, name: item.name), icon: "folder")
                ForEach(items.filter { $0.parentUri == item.uri }) { section in
                    row(LibrarySource(id: section.uri, name: section.name), icon: "folder")
                        .padding(.leading, 18)
                }
            }
            if let problem {
                Text(problem)
                Button("Try again") { Task { await refresh() } }
            }
        }
    }

    private func row(_ source: LibrarySource, icon: String) -> some View {
        #if SKIP
        Button { nav.openLibrary(source) } label: { Label(source.name, systemImage: icon) }
        #else
        NavigationLink(value: source) { Label(source.name, systemImage: icon) }
        #endif
    }

    private func refresh() async {
        do {
            let indexed = try await session.api.collections(viewer.did)
            items = nav.mergeNewCollections(with: indexed)
            problem = nil
        }
        catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }
}

struct LibraryCanvas: View {
    let viewer: Actor
    let source: LibrarySource
    @State private var draft = ""
    @State private var query = ""

    var body: some View {
        Gallery(endpoint: !query.isEmpty ? "searchLibrarySaves" : source == .all ? "getLibrarySaves" : source == .unsorted ? "getUnsortedSaves" : "getCollectionSaves",
                query: arguments, empty: "No saves here yet.").id(source.id + query)
            .navigationTitle(source.name).inlineTitle()
            .searchable(text: $draft, prompt: source == .unsorted ? "Search your library" : "Search \(source.name)")
            .onSubmit(of: .search) { query = draft.trimmingCharacters(in: .whitespacesAndNewlines) }
            .onChange(of: draft) { _, value in if value.isEmpty { query = "" } }
            .onChange(of: source) { _, _ in draft = ""; query = "" }
    }

    private var arguments: [URLQueryItem] {
        if !query.isEmpty {
            var args = [URLQueryItem(name: "q", value: query)]
            if source != .all && source != .unsorted { args.append(URLQueryItem(name: "collections", value: source.id)) }
            return args
        }
        if source == .unsorted { return [URLQueryItem(name: "actor", value: viewer.did)] }
        if source != .all { return [URLQueryItem(name: "collection", value: source.id)] }
        return []
    }
}

struct CollectionScreen: View {
    let item: CollectionItem
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var sections: [CollectionItem] = []
    var body: some View {
        VStack(spacing: 8) {
            if !sections.isEmpty {
                Menu {
                    ForEach(sections) { section in
                        Button(section.name) { nav.openCollection(section) }
                    }
                } label: { Label("Sections", systemImage: "folder") }
            }
            Gallery(endpoint: "getCollectionSaves", query: [URLQueryItem(name: "collection", value: item.uri)],
                    empty: "No saves in this collection yet.")
        }.background(CurrentsStyle.wash).navigationTitle(item.name).inlineTitle()
        .task(id: item.uri) {
            guard let did = item.uri.split(separator: "/").dropFirst().first else { return }
            let args = [URLQueryItem(name: "actor", value: String(did)), URLQueryItem(name: "parent", value: item.uri)]
            if let data = try? await session.api.request("/xrpc/is.currents.feed.getActorCollections", query: args),
               let page = try? JSONDecoder().decode(CollectionsPage.self, from: data) { sections = page.collections }
        }
    }
}

struct NewCollectionView: View {
    let items: [CollectionItem]
    var saveAfterCreating = false
    let created: (CollectionItem) -> Void
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var parent = ""
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        Form {
            TextField("Collection name", text: $name)
            Picker("Location", selection: $parent) {
                Text("My library").tag("")
                ForEach(items.filter { ($0.parentUri ?? "").isEmpty }) { item in
                    Text(item.name).tag(item.uri)
                }
            }.accessibilityIdentifier("newCollectionParent")
            Button(busy ? "Creating…" : saveAfterCreating ? "Create and save" : "Create") {
                Task {
                    busy = true
                    defer { busy = false }
                    do { created(try await session.api.createCollection(name, parent: parent)) }
                    catch { problem = session.message(for: error) }
                }
            }.disabled(name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || busy)
            if let problem { Text(problem) }
        }
        .navigationTitle("New collection")
        .toolbar {
            if !saveAfterCreating {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) }
            }
        }
        .interactiveDismissDisabled(busy)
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
                Button("Done") { dismiss() }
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
                Button(busy ? "Saving…" : "Save image") { Task { await submit() } }
                    .disabled(file == nil && remote.isEmpty)
                if let problem { Text(problem) }
            }
        }
        .disabled(busy)
        .navigationTitle("Add an image")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() }.disabled(busy) } }
        .interactiveDismissDisabled(busy)
    }

    private func submit() async {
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
