import SwiftUI

#if os(iOS) && !SKIP
import UIKit
#endif

private func hexValue(_ hex: String) -> Int? {
    guard hex.count == 7, hex.hasPrefix("#") else { return nil }
    let digits = String(hex.dropFirst())
    for digit in digits where !"0123456789abcdefABCDEF".contains(digit) { return nil }
    #if SKIP
    return digits.toIntOrNull(radix: 16)
    #else
    return Int(digits, radix: 16)
    #endif
}

func colorFromHex(_ hex: String) -> Color {
    guard let n = hexValue(hex) else { return CurrentsStyle.muted }
    return Color(red: Double((n >> 16) & 255) / 255, green: Double((n >> 8) & 255) / 255, blue: Double(n & 255) / 255)
}

struct LibrarySearchScope: Identifiable {
    let uri: String?
    let name: String
    var sectionURIs: [String]? = []
    var id: String { uri ?? "library" }

    static let library = LibrarySearchScope(uri: nil, name: "Library")
}

struct LibrarySearchButton: View {
    @Environment(MobileNavigation.self) private var nav

    var body: some View {
        Button { nav.path.append("librarySearch") } label: {
            Label("Search library", systemImage: "magnifyingglass")
        }
    }
}

struct SearchPage: View {
    var library: LibrarySearchScope? = nil
    var signIn: () -> Void = {}
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var text = ""
    @State private var scope = "images"
    @State private var color = ""
    @State private var searchPresented = false
    #if !SKIP
    @FocusState private var searchFocused: Bool
    #endif
    @State private var showingColors = false
    @State private var showingCollections = false
    @State private var initialized = false
    @State private var recent: [RecentSearch] = []
    @State private var historyError: String?
    @State private var historyVersion = 0
    @State private var historyWrite: Task<Void, Never>?
    @State private var suggestionsFor = ""
    @State private var users: [Actor] = []
    @State private var collections: [CollectionItem] = []
    @State private var filters: [LibrarySearchScope] = []
    @State private var status: SupporterStatus?
    @State private var statusProblem: String?
    @State private var result: Query?

    private struct Query: Hashable {
        let text: String
        let scope: String
        let color: String
        let library: Bool
        let collections: [String]
    }

    var body: some View {
        searchField
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .navigationTitle(library == nil ? "Search" : "Search Library").inlineTitle()
        .onAppear {
            if !initialized {
                initialized = true
                if let library { filters = [library] }
            }
        }
        .task(id: session.viewer?.did ?? "") {
            if library != nil { await loadStatus() }
        }
        .onChange(of: session.billingRevision) { _, _ in
            if !filters.isEmpty { Task { await loadStatus() } }
        }
        .task(id: nav.mode) {
            if nav.mode == .search && library == nil {
                await historyWrite?.value
                if !Task.isCancelled { await loadHistory() }
            }
        }
        .task(id: library?.id ?? "") {
            guard let scope = library, scope.sectionURIs == nil, let uri = scope.uri else { return }
            let owner = String(uri.split(separator: "/").dropFirst().first ?? "")
            let sections = (try? await session.api.collections(owner, parent: uri)) ?? []
            guard !Task.isCancelled, let index = filters.firstIndex(where: { $0.id == scope.id }),
                  filters[index].sectionURIs == nil else { return }
            filters[index].sectionURIs = sections.map { $0.uri }
        }
        .task(id: draft) {
            let query = draft
            guard query != result else { return }
            if query.text.isEmpty && query.color.isEmpty {
                result = nil
                return
            }
            do {
                try await Task.sleep(nanoseconds: 300_000_000)
                if library != nil || !query.color.isEmpty || result?.text == query.text {
                    result = query
                } else {
                    await suggest(query.text)
                }
            } catch {}
        }
        .sheet(isPresented: $showingCollections) {
            LibrarySearchFilters(selection: filters, apply: {
                filters = $0.isEmpty ? [.library] : $0
                result = draft
                showingCollections = false
            })
        }
        .sheet(isPresented: $showingColors) {
            NavigationStack {
                SearchColorSheet(initial: color, status: status, reloadStatus: loadStatus, apply: { selected in
                    color = selected
                    if selected.isEmpty { result = draft } else { submit(text) }
                    showingColors = false
                })
            }
        }
    }

    private struct RecentSearch: Codable, Hashable {
        let q: String
        let color: String?
    }

    private struct History: Decodable {
        let queries: [String]
        let entries: [RecentSearch]?
    }

    private func loadHistory() async {
        let version = historyVersion
        do {
            let data = try await session.api.request("/api/recent-searches", reload: true)
            guard !Task.isCancelled, version == historyVersion else { return }
            let history = try JSONDecoder().decode(History.self, from: data)
            recent = history.entries ?? history.queries.map { RecentSearch(q: $0, color: nil) }
            historyError = nil
        } catch {
            if !Task.isCancelled && version == historyVersion { historyError = session.message(for: error) }
        }
    }

    private func updateHistory(_ query: RecentSearch?, removing: Bool = false) {
        historyVersion += 1
        let version = historyVersion
        let api = session.api
        let previous = historyWrite
        historyWrite = Task {
            await previous?.value
            do {
                if let query {
                    let body = try JSONEncoder().encode(query)
                    let path = removing ? "/api/recent-searches/remove" : "/api/recent-searches"
                    _ = try await api.request(path, method: "POST", body: body, type: "application/json")
                } else {
                    _ = try await api.request("/api/recent-searches", method: "DELETE")
                }
                if version == historyVersion { await loadHistory() }
            } catch {
                if version == historyVersion { historyError = session.message(for: error) }
            }
        }
    }

    private func submit(_ value: String) {
        text = value
        let query = draft
        result = query
        searchPresented = true
        #if !SKIP
        searchFocused = false
        #endif
        if library == nil && (!query.text.isEmpty || !query.color.isEmpty) {
            updateHistory(RecentSearch(q: query.text, color: query.color.isEmpty ? nil : query.color))
        }
    }

    private func suggest(_ query: String) async {
        suggestionsFor = query
        users = []
        collections = []
        let args = [URLQueryItem(name: "q", value: query), URLQueryItem(name: "limit", value: "3")]
        async let people: Void = suggestUsers(query, args)
        async let folders: Void = suggestCollections(query, args)
        _ = await (people, folders)
    }

    private func suggestUsers(_ query: String, _ args: [URLQueryItem]) async {
        guard let data = try? await session.api.request("/xrpc/is.currents.actor.searchActors", query: args),
              !Task.isCancelled, draft.text == query else { return }
        users = (try? JSONDecoder().decode(ActorsPage.self, from: data).actors) ?? []
    }

    private func suggestCollections(_ query: String, _ args: [URLQueryItem]) async {
        let params = args + [URLQueryItem(name: "autocomplete", value: "true")]
        guard let data = try? await session.api.request("/xrpc/is.currents.feed.searchCollections", query: params),
              !Task.isCancelled, draft.text == query else { return }
        collections = (try? JSONDecoder().decode(CollectionsPage.self, from: data).collections) ?? []
    }

    private var suggestions: some View {
        let query = draft.text
        let term = query.lowercased()
        let history = query.isEmpty ? recent : Array(recent.filter {
            $0.q.lowercased().contains(term) || ($0.color ?? "").lowercased().contains(term)
        }.prefix(5))
        return List {
            if !history.isEmpty {
                Section {
                    ForEach(history, id: \.self) { value in
                        Button {
                            scope = "images"
                            color = value.color ?? ""
                            submit(value.q)
                        } label: {
                            if let hex = value.color {
                                Label {
                                    Text(value.q.isEmpty ? hex : value.q)
                                } icon: {
                                    Circle().fill(colorFromHex(hex)).frame(width: 19, height: 19)
                                        .overlay(Circle().stroke(.primary.opacity(0.18), lineWidth: 1))
                                }
                                .accessibilityLabel(value.q.isEmpty ? hex : value.q + ", " + hex)
                            } else {
                                Label(value.q, systemImage: "clock")
                            }
                        }
                            .swipeActions(edge: .trailing) {
                                Button(role: .destructive) {
                                    updateHistory(value, removing: true)
                                } label: {
                                    Label("Delete", systemImage: "trash")
                                }
                            }
                    }
                } header: {
                    HStack {
                        suggestionHeading("Recent searches")
                        Spacer()
                        if query.isEmpty {
                            Button("Clear") { updateHistory(nil) }.font(.subheadline)
                        }
                    }
                }
                .compactSuggestionSection()
            }
            if let historyError {
                Text(historyError).font(.footnote).foregroundStyle(.secondary)
            }
            if !query.isEmpty && suggestionsFor == query {
                if !users.isEmpty {
                    Section {
                        ForEach(users, id: \.did) { actor in
                            Button { nav.openProfile(actor) } label: { ActorDirectoryRow(actor: actor) }
                        }
                    } header: {
                        resultsHeading("Users", category: "users")
                    }
                    .compactSuggestionSection()
                }
                if !collections.isEmpty {
                    Section {
                        ForEach(collections) { item in
                            Button { nav.openCollection(item) } label: { SearchCollectionRow(item: item) }
                        }
                    } header: {
                        resultsHeading("Collections", category: "collections")
                    }
                    .compactSuggestionSection()
                }
            }
        }
        .listStyle(.plain)
        #if !SKIP
        .listSectionSpacing(4)
        .environment(\.defaultMinListHeaderHeight, 28)
        #endif
    }

    private func resultsHeading(_ title: LocalizedStringKey, category: String) -> some View {
        HStack {
            suggestionHeading(title)
            Spacer()
            Button("See all") {
                scope = category
                color = ""
                submit(text)
            }
            .font(.subheadline)
            .accessibilityLabel("See all " + category)
        }
    }

    private func suggestionHeading(_ title: LocalizedStringKey) -> some View {
        Text(title)
            .font(.footnote.weight(.medium))
            .foregroundStyle(.secondary)
            .accessibilityAddTraits(.isHeader)
    }

    private var nativeSearchText: Binding<String> {
        Binding(get: { text }, set: { value in
            if !value.isEmpty || (searchPresented && !showingColors) {
                if text != value && library == nil && color.isEmpty { result = nil }
                text = value
            }
        })
    }

    private var content: some View {
        VStack(spacing: 0) {
            #if SKIP
            searchActions
            #else
            if library != nil { searchActions }
            #endif
            if library == nil && draft.color.isEmpty && (draft.text.isEmpty || result?.text != draft.text) {
                suggestions
            } else {
                results
            }
        }
    }

    @ViewBuilder private var searchCategories: some View {
        Text("Images").tag("images")
        Text("Collections").tag("collections")
        Text("Users").tag("users")
    }

    @ViewBuilder private var searchField: some View {
        #if SKIP
        content.searchable(text: nativeSearchText, isPresented: $searchPresented, prompt: Text("Search"))
            .onSubmit(of: .search) { submit(text) }
        #else
        let field = content
            .searchable(text: nativeSearchText, tokens: searchTokens, isPresented: $searchPresented,
                        placement: .navigationBarDrawer(displayMode: .always), prompt: Text("Search")) { token in
                if token.id == "color" {
                    Label {
                        Text(token.title)
                    } icon: {
                        #if os(iOS)
                        if let symbol = UIImage(systemName: "circle.fill") {
                            Image(uiImage: symbol.withTintColor(UIColor(colorFromHex(token.title)), renderingMode: .alwaysOriginal))
                                .renderingMode(.original)
                        }
                        #else
                        Image(systemName: "circle.fill").foregroundStyle(colorFromHex(token.title))
                        #endif
                    }
                } else {
                    Text(token.title).lineLimit(1).accessibilityLabel(filterTitle)
                }
            }
            .onSubmit(of: .search) { submit(text) }
        if library == nil {
            let scoped = field.searchScopes($scope, activation: .onSearchPresentation) { searchCategories }
                .toolbar {
                    if scope == "images" {
                        ToolbarItem(placement: .topBarTrailing) { colorButton }
                    }
                }
                .searchPresentationToolbarBehavior(.avoidHidingContent)
            if #available(iOS 18, macOS 15, *) {
                scoped.searchFocused($searchFocused)
            } else { scoped }
        } else {
            field
        }
        #endif
    }

    private var filterButton: some View {
        Button { showingCollections = true } label: {
            Image(systemName: "line.3.horizontal.decrease")
                .font(.title3)
                .frame(width: 48, height: 48)
                #if !SKIP
                .contentShape([.interaction, .accessibility], Circle())
                #endif
        }
        .accessibilityLabel("Edit search scope")
        .accessibilityValue(filters.isEmpty ? "All images" : filters.map { $0.name }.joined(separator: ", "))
    }

    private var searchActions: some View {
        HStack(spacing: 8) {
            #if SKIP
            if library == nil {
                Picker("Search scope", selection: $scope) { searchCategories }.pickerStyle(.segmented)
            } else { Spacer(minLength: 0) }
            #else
            Spacer(minLength: 0)
            #endif
            if scope == "images" {
                if library != nil { filterButton.modifier(SearchActionSurface()) }
                #if SKIP
                if !filters.isEmpty {
                    Button { filters = [.library]; result = draft } label: {
                        Label(filterTitle, systemImage: "xmark")
                    }.accessibilityLabel("Remove library filter")
                }
                #endif
                #if SKIP
                if !color.isEmpty {
                    Button { color = ""; result = draft } label: {
                        Label(color, systemImage: "xmark")
                    }.accessibilityLabel("Remove color filter")
                }
                #endif
                colorButton.modifier(SearchActionSurface())
            }
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 12)
        .padding(.vertical, 4)
    }

    #if !SKIP
    private struct SearchToken: Identifiable {
        let id: String
        let title: String
    }

    private var searchTokens: Binding<[SearchToken]> {
        Binding(get: {
            guard scope == "images" else { return [] }
            var tokens: [SearchToken] = []
            if !filters.isEmpty {
                let name = filterTitle
                let truncated = name.count > 16 ? String(name.prefix(15)) + "…" : name
                tokens.append(SearchToken(id: "library", title: truncated))
            }
            if !color.isEmpty { tokens.append(SearchToken(id: "color", title: color)) }
            return tokens
        }, set: { tokens in
            guard scope == "images", searchPresented, !showingCollections, !showingColors else { return }
            if library != nil && !tokens.contains(where: { $0.id == "library" }) { filters = [.library] }
            if !color.isEmpty && !tokens.contains(where: { $0.id == "color" }) {
                color = ""
                result = nil
            }
        })
    }
    #endif

    private var filterTitle: String {
        if filters.count > 1 { return "\(filters.count) collections" }
        return filters.first?.name ?? ""
    }

    private var colorButton: some View {
        Button {
            guard session.viewer != nil else { signIn(); return }
            showingColors = true
            searchPresented = false
        } label: {
            Image(systemName: "paintpalette").font(.title3)
                .frame(width: 48, height: 48)
            #if !SKIP
            .contentShape([.interaction, .accessibility], Circle())
            #endif
        }
        .accessibilityLabel("Search by color")
        .accessibilityValue(color)
    }

    private var draft: Query {
        Query(text: text.trimmingCharacters(in: .whitespacesAndNewlines), scope: scope,
              color: scope == "images" ? color : "", library: !filters.isEmpty,
              collections: Array(Set(filters.compactMap { $0.uri } + filters.flatMap { $0.sectionURIs ?? [] })).sorted())
    }

    @ViewBuilder private var results: some View {
        Group {
            if !filters.isEmpty && color.isEmpty && status?.allowsSupporterFeatures == false {
                VStack(spacing: 10) {
                    Label("Supporter feature", systemImage: "lock").font(.headline)
                    #if os(iOS) && !SKIP
                    if status?.storeKit == true {
                        NavigationLink("View plans") { SubscriptionSettings() }.buttonStyle(.bordered)
                    }
                    #endif
                    Text("Searching your library by text is available to Currents supporters.")
                        .foregroundStyle(.secondary)
                }
                .multilineTextAlignment(.center)
                .padding(24)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if !filters.isEmpty && color.isEmpty && status == nil {
                if let statusProblem {
                    VStack(spacing: 12) {
                        Text(statusProblem)
                        Button("Try again") { Task { await loadStatus() } }
                    }.frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    CenteredProgress(title: "Checking subscription")
                }
            } else if let result, result.library == !filters.isEmpty, result.scope == scope,
                      result.collections == draft.collections, result.color == draft.color,
                      !result.text.isEmpty || !result.color.isEmpty {
                matches(result).id(result)
            } else {
                Color.clear
            }
        }
    }

    @ViewBuilder private func matches(_ query: Query) -> some View {
        if query.scope == "images" {
            let endpoint = query.color.isEmpty
                ? (query.library ? "searchLibrarySaves" : "searchSaves")
                : "searchSavesByColor"
            Gallery(endpoint: endpoint, query: parameters(query), empty: "No images found.", organizing: query.library)
        } else {
            DirectoryResults(query: query.text, type: query.scope)
        }
    }

    private func parameters(_ query: Query) -> [URLQueryItem] {
        var args = [URLQueryItem(name: "q", value: query.text)]
        if !query.color.isEmpty {
            args.append(URLQueryItem(name: "color", value: query.color))
            if query.library { args.append(URLQueryItem(name: "library", value: "true")) }
        }
        args.append(contentsOf: query.collections.map { URLQueryItem(name: "collections", value: $0) })
        return args
    }

    private func loadStatus() async {
        guard session.viewer != nil else { return }
        statusProblem = nil
        do {
            let data = try await session.api.request("/api/supporter/status", reload: true)
            try Task.checkCancellation()
            status = try JSONDecoder().decode(SupporterStatus.self, from: data)
        } catch {
            if !Task.isCancelled { statusProblem = session.message(for: error) }
        }
    }
}

private struct SearchActionSurface: ViewModifier {
    @ViewBuilder func body(content: Content) -> some View {
        #if SKIP
        content.background(CurrentsStyle.surface.clipShape(Circle()))
        #else
        if #available(iOS 26, macOS 26, *) {
            content.glassEffect(.regular.interactive(), in: Circle())
        } else {
            content.background(.regularMaterial, in: Circle())
        }
        #endif
    }
}

private struct LibrarySearchFilters: View {
    @State var selection: [LibrarySearchScope]
    let apply: ([LibrarySearchScope]) -> Void
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var items: [CollectionItem] = []
    @State private var filter = ""
    @State private var sectionFilter = ""
    @State private var path: [String] = []
    @State private var loadedSections: [CollectionItem] = []
    @State private var fetchedParents: Set<String> = []
    @State private var sectionProblem: String?
    @State private var loadingSections = false
    @State private var loading = true
    @State private var error: String?

    var body: some View {
        NavigationStack(path: $path) {
            rootList
                .navigationDestination(for: String.self) { uri in
                    if let parent = items.first(where: { $0.uri == uri }) {
                        sectionList(parent)
                    }
                }
        }
    }

    private var rootList: some View {
        let term = collectionQuery
        let matches = items.filter {
            term.isEmpty ? ($0.parentUri ?? "").isEmpty : $0.name.localizedCaseInsensitiveContains(term)
        }
        return VStack(spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: "line.3.horizontal.decrease")
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                TextField("Filter collections", text: $filter)
                    .textFieldStyle(.plain)
            }
            .padding(.horizontal, 14)
            .frame(minHeight: 44)
            .background(CurrentsStyle.muted.clipShape(Capsule()))
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            List {
                if !selection.isEmpty {
                    Button("Clear filters") { selection = [] }
                }
                if collectionQuery.isEmpty {
                    row(.library)
                    row(LibrarySearchScope(uri: "", name: "Unsorted"))
                }
                if !term.isEmpty && matches.isEmpty && !loading {
                    Text("No matching collections.").foregroundStyle(.secondary)
                }
                ForEach(matches) { item in
                    let scope = collectionScope(item)
                    let sections = children(of: item)
                    row(scope, item: item, opensSections: max(item.sectionCount ?? 0, sections.count) > 0)
                }
                if loading { ProgressView("Loading collections") }
                if let error {
                    Text(error)
                    Button("Try again") { Task { await load() } }
                }
            }
        }
        .navigationTitle("Search in").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            ToolbarItem(placement: .confirmationAction) {
                Button("Done") { apply(selection) }.sheetConfirmationStyle()
            }
        }
        .task { await load() }
    }

    private func sectionList(_ parent: CollectionItem) -> some View {
        let sections = children(of: parent)
        let term = sectionFilter.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = sections.filter { term.isEmpty || $0.name.localizedCaseInsensitiveContains(term) }
        let whole = LibrarySearchScope(uri: parent.uri, name: parent.name, sectionURIs: sections.map { $0.uri })
        return List {
            if term.isEmpty {
                row(whole, item: parent, title: "Whole collection")
                    .disabled(loadingSections || sectionProblem != nil || (!fetchedParents.contains(parent.uri) && sections.count < (parent.sectionCount ?? 0)))
            } else if matches.isEmpty && !loadingSections {
                Text("No matching sections.").foregroundStyle(.secondary)
            }
            ForEach(matches) { section in
                row(collectionScope(section), item: section, title: section.name)
            }
            if loadingSections { ProgressView("Loading sections") }
            if let sectionProblem {
                Text(sectionProblem)
                Button("Try again") { Task { await loadSections(parent) } }
            }
        }
        .searchable(text: $sectionFilter, prompt: "Filter sections")
        .onDisappear { sectionFilter = "" }
        .navigationTitle(parent.name).inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Done") { apply(selection) }.sheetConfirmationStyle()
            }
        }
        .task(id: parent.uri) { await loadSections(parent) }
    }

    private func children(of parent: CollectionItem) -> [CollectionItem] {
        let fetched = loadedSections.filter { $0.parentUri == parent.uri }
        let fetchedURIs = Set(fetched.map { $0.uri })
        return nav.libraryOrder(fetched + items.filter { $0.parentUri == parent.uri && !fetchedURIs.contains($0.uri) })
    }

    private func loadSections(_ parent: CollectionItem) async {
        sectionProblem = nil
        guard !fetchedParents.contains(parent.uri),
              children(of: parent).count < (parent.sectionCount ?? 0) else { return }
        loadingSections = true
        defer { loadingSections = false }
        do {
            let owner = String(parent.uri.split(separator: "/").dropFirst().first ?? "")
            let fetched = try await session.api.collections(owner, parent: parent.uri)
            try Task.checkCancellation()
            loadedSections.append(contentsOf: fetched)
            fetchedParents.insert(parent.uri)
            if let index = selection.firstIndex(where: { $0.uri == parent.uri }) {
                selection[index].sectionURIs = children(of: parent).map { $0.uri }
            }
        } catch {
            if !Task.isCancelled { sectionProblem = session.message(for: error) }
        }
    }

    private var collectionQuery: String {
        filter.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private func collectionScope(_ item: CollectionItem) -> LibrarySearchScope {
        let parent = items.first { $0.uri == item.parentUri }
        return LibrarySearchScope(uri: item.uri,
            name: parent.map { $0.name + " › " + item.name } ?? item.name)
    }

    private func collectionSummary(_ item: CollectionItem) -> String {
        let saves = item.saveCount ?? 0
        let sections = item.sectionCount ?? 0
        let saveLabel = saves == 1 ? "1 save" : "\(saves) saves"
        guard sections > 0 else { return saveLabel }
        let sectionLabel = sections == 1 ? "1 section" : "\(sections) sections"
        return saveLabel + " · " + sectionLabel
    }

    private func row(_ scope: LibrarySearchScope, item: CollectionItem? = nil, title: String? = nil,
                     opensSections: Bool = false) -> some View {
        let summary = item.map { collectionSummary($0) } ?? ""
        let sectionIDs = opensSections ? item.map { children(of: $0).map { $0.uri } } ?? [] : []
        let selected = selection.contains { $0.id == scope.id || sectionIDs.contains($0.id) }
        return Button {
            if opensSections { path.append(scope.id) }
            else if selected { selection.removeAll { $0.id == scope.id } }
            else if scope.uri == nil { selection = [scope] }
            else {
                selection.removeAll { $0.uri == nil }
                selection.append(scope)
            }
        } label: {
            HStack(spacing: 12) {
                if let item {
                    CollectionThumbnail(item: item, prefs: session.prefs)
                } else if scope.uri == "", let viewer = session.viewer {
                    ActorAvatar(actor: viewer, size: 44)
                } else {
                    Image(systemName: "photo.on.rectangle")
                        .foregroundStyle(.secondary)
                        .frame(width: 44, height: 44)
                        .background(CurrentsStyle.muted.clipShape(RoundedRectangle(cornerRadius: 8)))
                        .accessibilityHidden(true)
                }
                VStack(alignment: .leading, spacing: 2) {
                    collectionMatch(title ?? scope.name, title == nil ? collectionQuery : sectionFilter)
                    if !summary.isEmpty {
                        Text(summary).font(.caption).foregroundStyle(.secondary)
                    }
                }
                Spacer()
                if selected { Image(systemName: "checkmark").accessibilityHidden(true) }
                if opensSections { Image(systemName: "chevron.right").foregroundStyle(.secondary).accessibilityHidden(true) }
            }
        }
        .accessibilityLabel(title ?? scope.name)
        .accessibilityValue(summary)
        .accessibilityAddTraits(selected ? AccessibilityTraits.isSelected : [])
    }

    private func load() async {
        guard let viewer = session.viewer else { loading = false; return }
        loading = true
        error = nil
        defer { loading = false }
        do {
            async let own = session.api.collections(viewer.did)
            async let favourites = session.api.favouriteCollections(viewer.did)
            let indexed = try await own
            let starred = (try? await favourites) ?? []
            try Task.checkCancellation()
            let ownItems = nav.mergeNewCollections(with: indexed)
            let ownURIs = Set(ownItems.map { $0.uri })
            items = nav.libraryOrder(ownItems + nav.mergeFavourites(with: starred).filter { !ownURIs.contains($0.uri) })
        } catch {
            if !Task.isCancelled { self.error = session.message(for: error) }
        }
    }
}

private struct SearchColorSheet: View {
    let initial: String
    let status: SupporterStatus?
    let reloadStatus: () async -> Void
    let apply: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var hex = ""
    #if !SKIP
    @Environment(\.self) private var environment
    #endif

    var body: some View {
        Form {
            Section {
                #if SKIP
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 44))], spacing: 2) {
                    ForEach(["#dc2626", "#ea580c", "#eab308", "#16a34a", "#0284c7", "#9333ea"], id: \.self) { swatch in
                        Button { hex = swatch } label: {
                            Circle().fill(colorFromHex(swatch)).frame(width: 28, height: 28)
                                .frame(width: 44, height: 44)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(swatch)
                    }
                }
                #else
                ColorPicker("Color", selection: Binding(get: { colorFromHex(hex) }, set: { color in
                    let rgb = color.resolve(in: environment)
                    hex = String(format: "#%02x%02x%02x", channel(rgb.red), channel(rgb.green), channel(rgb.blue))
                }), supportsOpacity: false)
                #endif
                TextField("Hex color", text: $hex).autocorrectionDisabled()
                if !initial.isEmpty {
                    Button("Clear color") { apply("") }
                }
            } footer: {
                if status?.allowsSupporterFeatures == false, let remaining = status?.colorTrialsLeft {
                    if remaining == 1 { Text("1 free color search remaining.") }
                    else if remaining > 1 { Text("\(remaining) free color searches remaining.") }
                    else { Text("You can still search with colors you’ve already tried.") }
                }
            }
        }
        .navigationTitle("Search by color").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            ToolbarItem(placement: .confirmationAction) {
                Button("Apply") { apply(hex.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()) }
                    .sheetConfirmationStyle()
                    .disabled(hexValue(hex.trimmingCharacters(in: .whitespacesAndNewlines)) == nil)
            }
        }
        .onAppear { hex = initial.isEmpty ? "#0284c7" : initial }
        .task { await reloadStatus() }
    }

    #if !SKIP
    private func channel(_ component: Float) -> Int {
        Int((max(0, min(1, component)) * 255).rounded())
    }
    #endif
}


private extension View {
    @ViewBuilder func compactSuggestionSection() -> some View {
        #if SKIP
        self
        #else
        if #available(iOS 26, macOS 26, *) {
            self.listSectionMargins(.vertical, 2)
        } else {
            self
        }
        #endif
    }
}
