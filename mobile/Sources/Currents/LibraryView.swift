import SwiftUI
import SkipKit

struct LibraryView: View {
    let viewer: Actor
    @Environment(Session.self) private var session
    @State private var items: [CollectionItem] = []
    @State private var problem: String?

    @State private var libraryOpen = false
    @State private var source = ""
    @State private var filter = ""
    @State private var searching = false
    @State private var query = ""
    @Environment(MobileNavigation.self) private var nav

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Button { libraryOpen = true } label: { Image(systemName: "sidebar.left").frame(width: 44, height: 48) }
                    .accessibilityLabel("Open library sidebar")
                Text(source == "unsorted" ? "Unsorted" : items.first(where: { $0.uri == source })?.name ?? "My library")
                    .lineLimit(1).fontWeight(.medium)
                Spacer()
                Button { searching.toggle() } label: { Image(systemName: "magnifyingglass").frame(width: 48, height: 48) }
                    .accessibilityLabel("Search your library")
            }.padding(.horizontal, 8)
            if searching {
                HStack {
                    TextField("Search your library…", text: $filter).onSubmit { query = filter }
                    Button("Done") { query = filter; searching = false }
                }.padding()
            }
            if let problem { Button(problem + " Try again") { Task { await refresh() } } }
            Gallery(endpoint: !query.isEmpty ? "searchLibrarySaves" : source.isEmpty ? "getLibrarySaves" : source == "unsorted" ? "getUnsortedSaves" : "getCollectionSaves",
                    query: arguments, empty: "No saves here yet.").id(source + query)
        }
        .task { await refresh() }
        .sheet(isPresented: $libraryOpen) {
            NavigationStack {
                List {
                    Button("Explore") { libraryOpen = false; nav.home() }
                    Button("My library") { select("") }
                    Button("Profile (Unsorted)") { select("unsorted") }
                    ForEach(items.filter { ($0.parentUri ?? "").isEmpty }) { item in
                        Button(item.name) { select(item.uri) }
                        ForEach(items.filter { $0.parentUri == item.uri }) { section in
                            Button(section.name) { select(section.uri) }.padding(.leading, 20)
                        }
                    }
                }.navigationTitle("My library")
            }
        }
    }

    private func select(_ uri: String) {
        source = uri
        query = ""
        filter = ""
        libraryOpen = false
    }

    private var arguments: [URLQueryItem] {
        if !query.isEmpty {
            var args = [URLQueryItem(name: "q", value: query)]
            if !source.isEmpty && source != "unsorted" { args.append(URLQueryItem(name: "collections", value: source)) }
            return args
        }
        if source == "unsorted" { return [URLQueryItem(name: "actor", value: viewer.did)] }
        if !source.isEmpty { return [URLQueryItem(name: "collection", value: source)] }
        return []
    }

    private func refresh() async {
        do {
            items = try await session.api.collections(viewer.did)
            problem = nil
        } catch { problem = session.message(for: error) }
    }
}

struct CollectionScreen: View {
    let item: CollectionItem
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var sections: [CollectionItem] = []
    var body: some View {
        VStack(spacing: 8) {
            PageHeader(home: { nav.home() }, back: { if !nav.path.isEmpty { nav.path.removeLast() } })
            Text(item.name).font(CurrentsStyle.font(20, relativeTo: .headline)).fontWeight(.semibold)
            if !sections.isEmpty {
                Menu {
                    ForEach(sections) { section in
                        Button(section.name) { nav.openCollection(section) }
                    }
                } label: { Label("Sections", systemImage: "folder") }
            }
            Gallery(endpoint: "getCollectionSaves", query: [URLQueryItem(name: "collection", value: item.uri)],
                    empty: "No saves in this collection yet.")
        }.background(CurrentsStyle.wash).mobilePage()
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
            }
            Button(busy ? "Creating…" : "Create") {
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
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) } }
        .interactiveDismissDisabled(busy)
    }
}

func destinationName(_ item: CollectionItem, among items: [CollectionItem]) -> String {
    if let parent = items.first(where: { $0.uri == item.parentUri }) { return parent.name + " / " + item.name }
    return item.name
}

struct DestinationView: View {
    let existing: [String]
    let save: (CollectionItem?) async throws -> Void
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var items: [CollectionItem] = []
    @State private var working = false
    @State private var problem: String?

    var body: some View {
        List {
            row(nil)
            ForEach(items) { item in row(item) }
            if working { ProgressView("Please wait") }
            if let problem {
                Text(problem)
                Button("Reload collections") { Task { await load() } }
            }
        }
        .disabled(working)
        .navigationTitle("Save to")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(working) } }
        .interactiveDismissDisabled(working)
        .task { await load() }
    }

    private func row(_ item: CollectionItem?) -> some View {
        let saved = existing.contains(item?.uri ?? "")
        let name = item.map { destinationName($0, among: items) } ?? "Unsorted"
        return Button {
            Task {
                working = true
                defer { working = false }
                do { try await save(item) }
                catch { problem = session.message(for: error) }
            }
        } label: {
            Label(saved ? name + ", saved" : name, systemImage: saved ? "checkmark" : item == nil ? "tray" : "folder")
        }.disabled(saved)
    }

    private func load() async {
        guard let viewer = session.viewer else { return }
        working = true
        defer { working = false }
        do { items = try await session.api.collections(viewer.did); problem = nil }
        catch { problem = session.message(for: error) }
    }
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
                    else { TextField("Or paste an image URL", text: $remote).disableAutocorrection(true) }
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
