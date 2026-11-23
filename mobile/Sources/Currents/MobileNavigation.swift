import SwiftUI
import Observation

struct ImageRun {
    var selected: Save
    let images: [Save]
}

@MainActor @Observable final class MobileNavigation {
    var path: [String] = []
    var runs: [String: ImageRun] = [:]
    var collections: [String: CollectionItem] = [:]
    var actors: [String: Actor] = [:]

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
    var mode = "Explore"
    var search = ""
    var searchType = "images"
    var color = ""
    var level = "0"
    var hidden: Set<String> = []
    var exploreDestination: String?

    func remember(_ uri: String?, viewer: Actor?) {
        guard let viewer else { return }
        UserDefaults.standard.set(uri ?? "", forKey: "lastCollection." + viewer.did)
        if mode == "Explore", let uri, !uri.isEmpty { exploreDestination = uri }
    }

    func open(_ save: Save, in images: [Save]) {
        let key = UUID().uuidString
        runs[key] = ImageRun(selected: save, images: images)
        path.append(key)
    }

    func home() {
        path = []
        mode = "Explore"
        search = ""
        color = ""
    }
}

struct ContentView: View {
    @Environment(Session.self) private var session
    @State private var nav = MobileNavigation()
    @State private var panel = ""
    @State private var collections: [CollectionItem] = []
    @State private var notice: String?
    @AppStorage("appearance") private var appearance = "System"
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        NavigationStack(path: $nav.path) {
            ZStack(alignment: .bottom) {
                CurrentsStyle.wash.ignoresSafeArea()
                if nav.mode == "Profile", let viewer = session.viewer {
                    ActorLibrary(actor: viewer).padding(.top, 64)
                    VStack { PageHeader(home: { nav.home() }); Spacer() }
                } else if nav.mode == "Organize", let viewer = session.viewer {
                    LibraryView(viewer: viewer)
                } else {
                    results
                    VStack { PageHeader(home: { nav.home() }); Spacer() }
                }
                VStack(spacing: 6) {
                    if !nav.search.isEmpty || !nav.color.isEmpty {
                        Button(nav.search.isEmpty ? nav.color : nav.search) { panel = "Search" }
                            .padding(.horizontal, 12).padding(.vertical, 5)
                            .background(CurrentsStyle.surface).clipShape(Capsule())
                    }
                    bottomBar
                }.padding(.bottom, 8)
            }
            .mobilePage()
            .navigationDestination(for: String.self) { key in
                if let run = nav.runs[key] { SaveDetail(key: key, run: run) }
                else if let collection = nav.collections[key] { CollectionScreen(item: collection) }
                else if let actor = nav.actors[key] { ActorLibrary(actor: actor) }
            }
        }
        .environment(nav)
        .font(CurrentsStyle.font(16))
        .foregroundStyle(CurrentsStyle.ink)
        .tint(CurrentsStyle.ink)
        .preferredColorScheme(appearance == "Dark" ? .dark : appearance == "Light" ? .light : nil)
        .onChange(of: nav.path) { previous, path in
            for key in previous where !path.contains(key) {
                nav.runs.removeValue(forKey: key)
                nav.collections.removeValue(forKey: key)
                nav.actors.removeValue(forKey: key)
            }
        }
        .onChange(of: nav.mode) { _, _ in nav.exploreDestination = nil }
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { panel = "" } })) {
            NavigationStack {
                if panel == "Search" { SearchCommand { panel = "" } }
                else if panel == "Upload" { UploadView(items: collections) }
                else if panel == "Collection" { NewCollectionView(items: collections) { item in collections.append(item); panel = "" } }
                else if panel == "Settings" { AccountView() }
                else { SignInView().navigationTitle("Log in") }
            }.environment(nav)
        }
        .task(id: session.viewer?.did) {
            guard let actor = session.viewer else { return }
            if let data = try? await session.api.request("/api/feed/preferences"),
               let preference = try? JSONDecoder().decode(DefaultFeed.self, from: data) {
                nav.level = preference.defaultFeed == "new-worlds" ? "-1" : preference.defaultFeed == "general" ? "0" : "1"
            }
            do { collections = try await session.api.collections(actor.did) }
            catch { notice = session.message(for: error) }
        }
        .alert("Currents", isPresented: Binding(get: { notice != nil }, set: { if !$0 { notice = nil } })) {
            Button("OK") { notice = nil }
        } message: { Text(notice ?? "") }
    }

    private struct DefaultFeed: Decodable { let defaultFeed: String }

    @ViewBuilder private var results: some View {
        if !nav.color.isEmpty {
            Gallery(endpoint: "searchSavesByColor", query: [URLQueryItem(name: "color", value: nav.color),
                    URLQueryItem(name: "q", value: nav.search)], empty: "No matching images.", topInset: 68)
                .id(nav.color + nav.search)
        } else if nav.search.isEmpty {
            Gallery(endpoint: "getFeed", query: [URLQueryItem(name: "personalized", value: nav.level)],
                    empty: "No images in this feed yet.", topInset: 68).id(nav.level)
        } else if nav.searchType == "images" {
            Gallery(endpoint: "searchSaves", query: [URLQueryItem(name: "q", value: nav.search)],
                    empty: "No images found.", topInset: 68).id(nav.search)
        } else { DirectoryResults(query: nav.search, type: nav.searchType).id(nav.searchType + nav.search) }
    }

    private var bottomBar: some View {
        HStack(spacing: 2) {
            if let actor = session.viewer {
                Menu {
                    Button("Profile") { nav.mode = "Profile" }
                    Button("Settings") { panel = "Settings" }
                    Button("Sign out") { Task { try? await session.signOut() } }
                } label: {
                    if let avatar = actor.avatar, let url = URL(string: avatar) {
                        AsyncImage(url: url) { image in image.resizable().scaledToFill() }
                            placeholder: { Image(systemName: "person") }
                            .frame(width: 38, height: 38).clipShape(Circle()).frame(width: 44, height: 48)
                    } else { icon("person.crop.circle") }
                }.accessibilityLabel("Account menu")
                Menu {
                    Link("Import from Pinterest", destination: CurrentsAPI.address("/import/pinterest"))
                    Link("Blog", destination: CurrentsAPI.address("/blog"))
                    Link("Feedback", destination: CurrentsAPI.address("/feedback"))
                    Button("Settings") { panel = "Settings" }
                } label: { icon("line.3.horizontal") }.accessibilityLabel("Menu")
                Menu {
                    Button("Create collection") { panel = "Collection" }
                    Button("Upload images") { panel = "Upload" }
                } label: { icon("plus") }.accessibilityLabel("Add")
                Menu {
                    Button("Explore") { nav.home() }
                    Button("Organize") { nav.search = ""; nav.color = ""; nav.mode = "Organize" }
                } label: { icon(nav.mode == "Organize" ? "folder" : "safari") }.accessibilityLabel("Switch mode")
            } else {
                Button { panel = "Login" } label: { SolidPill(title: "Log in").frame(minHeight: 48) }
                Menu {
                    ForEach(["System", "Light", "Dark"], id: \.self) { value in
                        Button(value) { appearance = value }
                    }
                } label: { icon(scheme == .dark ? "moon" : "sun.max") }.accessibilityLabel("Toggle theme")
            }
            Button { panel = "Search" } label: { icon("magnifyingglass") }.accessibilityLabel("Search")
            if nav.mode == "Explore" && nav.search.isEmpty && nav.color.isEmpty {
                Menu {
                    ForEach(["Personal", "General", "New worlds"], id: \.self) { label in
                        Button(label) {
                            if session.viewer == nil && label != "General" { panel = "Login" }
                            else { nav.level = label == "Personal" ? "1" : label == "General" ? "0" : "-1" }
                        }
                    }
                } label: { FlowIcon(level: nav.level).frame(width: 44, height: 48) }
                .accessibilityLabel("Adjust personalization")
            }
        }
        .buttonStyle(.plain).padding(.horizontal, 6).padding(.vertical, 3)
        .background(.thinMaterial).background(CurrentsStyle.surface.opacity(0.7))
        .clipShape(Capsule()).overlay { Capsule().stroke(CurrentsStyle.subtle.opacity(0.22), lineWidth: 1) }
        .shadow(color: .black.opacity(0.15), radius: 4, y: 2)
    }

    private func icon(_ symbol: String) -> some View {
        Image(systemName: symbol).font(.system(size: session.viewer == nil ? 17 : 21))
            .frame(width: 44, height: 48)
    }
}

struct SearchCommand: View {
    let done: () -> Void
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var text = ""
    @State private var color = ""
    @State private var colors = false
    @FocusState private var focused: Bool
    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Image(systemName: "magnifyingglass").accessibilityHidden(true)
                TextField(colors ? "Describe it too (optional)…" : "Search…", text: $text)
                    .focused($focused).onSubmit { if !text.isEmpty { submit("images") } }
                Button { colors.toggle() } label: {
                    Image(systemName: "paintpalette").frame(width: 48, height: 48)
                }.accessibilityLabel("Search by color")
            }
            Divider()
            if colors {
                if session.viewer == nil { SignInView() }
                else {
                    TextField("Hex color", text: $color)
                    HStack {
                        ForEach(["#dc2626","#ea580c","#eab308","#16a34a","#0284c7","#9333ea"], id: \.self) { hex in
                            Button { color = hex } label: {
                                Circle().fill(colorFromHex(hex)).frame(width: 30, height: 30)
                            }.accessibilityLabel(hex)
                        }
                    }
                    Button("Search this color") { submit("images") }
                        .disabled(color.count != 7 || !color.hasPrefix("#"))
                }
            } else {
                ForEach(["images", "collections", "users"], id: \.self) { type in
                    Button {
                        submit(type)
                    } label: {
                        Label(text.isEmpty ? "Search \(type)" : "Search \(type) for “\(text)”",
                              systemImage: type == "images" ? "photo" : type == "users" ? "person.2" : "folder")
                            .frame(minHeight: 44)
                    }.disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            Spacer()
        }.padding().onAppear { text = nav.search; color = nav.color; colors = !color.isEmpty; focused = true }
        .presentationDetents([.medium, .large])
    }

    private func submit(_ type: String) {
        nav.mode = "Explore"
        nav.search = text.trimmingCharacters(in: .whitespacesAndNewlines)
        nav.searchType = type
        nav.color = colors ? color : ""
        done()
    }
}

func colorFromHex(_ hex: String) -> Color {
    guard let n = Int(hex.replacingOccurrences(of: "#", with: ""), radix: 16) else { return CurrentsStyle.muted }
    return Color(red: Double((n >> 16) & 255) / 255, green: Double((n >> 8) & 255) / 255, blue: Double(n & 255) / 255)
}
