import SwiftUI

struct SaveDetail: View {
    let key: String
    let run: ImageRun
    let organizing: Bool
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var current: String
    @State private var revealed = false
    @State private var focus = false
    @State private var safetyAction = ""
    @State private var panel = ""
    @State private var showsCollections = false
    @State private var collectionToOpen: CollectionItem?
    @State private var sheetAction: ImageAction?
    @State private var actionBusy = false
    @State private var actionProblem: String?
    @State private var inspectorTab = "Details"
    @State private var editedSaves: [String: Save] = [:]

    init(key: String, run: ImageRun, organizing: Bool) {
        self.key = key
        self.run = run
        self.organizing = organizing
        _current = State(initialValue: run.selected.uri)
    }

    private var save: Save { editedSaves[current] ?? run.images.first { $0.uri == current } ?? run.selected }

    var body: some View {
        GeometryReader { geometry in
            ZStack(alignment: .top) {
                CurrentsStyle.wash.ignoresSafeArea()
                if organizing && inspectorTab == "Details" {
                    ScrollView {
                        VStack(spacing: 12) {
                            imageStage(height: max(180.0, geometry.size.height * 0.45))
                            OrganizeImageDetails(save: save, actionBusy: actionBusy, runAction: runAction,
                                openDestinations: { panel = "Save" },
                                onEdit: { updated in editedSaves[updated.uri] = updated })
                        }.padding(.horizontal, 12).padding(.bottom, 16)
                    }.id(current)
                } else {
                    Gallery(endpoint: "getRelatedSaves", query: [URLQueryItem(name: "uri", value: current)],
                            empty: organizing ? "No related images found." : "",
                            header: organizing ? nil : AnyView(exploreHeader(width: geometry.size.width, height: geometry.size.height)))
                        .id(current)
                }
            }
        }
        .navigationTitle("").inlineTitle()
        .sheet(isPresented: Binding(get: { !safetyAction.isEmpty }, set: { if !$0 { safetyAction = "" } })) {
            AccountSafetySheet(actor: save.author, action: safetyAction)
        }
        .toolbar {
            if organizing {
                ToolbarItem(placement: .principal) {
                    Picker("Image view", selection: $inspectorTab) {
                        Text("Details").tag("Details")
                        Text("Related").tag("Related")
                    }
                    .pickerStyle(.segmented)
                    .fixedSize(horizontal: true, vertical: false)
                    .accessibilityIdentifier("organizeImageTabs")
                }
            }
        }
        .onChange(of: current) { _, _ in
            revealed = false
            showsCollections = false
            if var entry = nav.runs[key] { entry.selected = save; nav.runs[key] = entry }
        }
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { panel = "" } })) {
            ImageActions(save: save, mode: panel == "Actions" ? SaveSheetMode.actions : SaveSheetMode.destinations,
                         initialAction: panel == "Actions" ? sheetAction : nil)
        }
        .sheet(isPresented: $showsCollections, onDismiss: openSelectedCollection) {
            NavigationStack {
                ImageCollections(uri: current) { collection in
                    collectionToOpen = collection
                    showsCollections = false
                }
                .navigationTitle("In other collections")
                .inlineTitle()
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Close") { showsCollections = false }
                    }
                }
            }
            #if os(iOS) && !SKIP
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
            .presentationContentInteraction(.resizes)
            #endif
        }
        .alert("Image actions", isPresented: Binding(get: { actionProblem != nil }, set: { if !$0 { actionProblem = nil } })) {
            Button("OK") { actionProblem = nil }
        } message: {
            Text(actionProblem ?? "")
        }
        #if os(macOS)
        .sheet(isPresented: $focus) { ImageFocus(save: save, reveal: revealed) }
        #else
        .fullScreenCover(isPresented: $focus) { ImageFocus(save: save, reveal: revealed) }
        #endif
    }

    private func exploreHeader(width: CGFloat, height: CGFloat) -> some View {
        let usableHeight = max(180.0, height - 303)
        let imageHeight = (width - 16) / save.content.aspect
        let stageHeight = save.content.aspect < 1.0 / 3.0 ? max(usableHeight, imageHeight) : usableHeight
        return VStack(alignment: .leading, spacing: 16) {
            imageStage(height: stageHeight)
            if let note = save.text, !note.isEmpty { Text(note) }
            HStack {
                if let source = save.originUrl, let url = URL(string: source),
                   ["https", "http"].contains(url.scheme ?? ""), let host = url.host {
                    Link(destination: url) { Label("Source: \(host)", systemImage: "arrow.up.right.square") }
                        .font(CurrentsStyle.font(14))
                }
                Spacer()
                actionsMenu
            }.foregroundStyle(CurrentsStyle.subtle)
            if let credit = save.content.attribution?.credit { Text("Credit: \(credit)").font(.footnote) }
            if let license = save.content.attribution?.license { Text("License: \(license)").font(.footnote) }
            otherCollections
            HStack {
                Spacer()
                Button { panel = "Save" } label: {
                    SolidPill(title: nav.destinations(for: save).isEmpty ? "Save" : "Saved")
                }.buttonStyle(.plain).frame(minHeight: 48)
                Spacer()
            }.padding(.vertical, 8)
            Text("Related").font(CurrentsStyle.font(18, relativeTo: .headline)).fontWeight(.medium)
                .accessibilityAddTraits(.isHeader).padding(.bottom, 12)
        }
    }

    private func imageStage(height: CGFloat) -> some View {
        TabView(selection: $current) {
            ForEach(run.images) { original in
                let item = editedSaves[original.uri] ?? original
                let allow = session.prefs.visibility(item) == "show" || (item.uri == current && revealed)
                Button {
                    if allow { focus = true } else { revealed = true }
                } label: {
                    MediaTile(save: item, width: 1440, ratio: item.content.aspect, reveal: item.uri == current && revealed)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }.buttonStyle(.plain)
                .accessibilityLabel(allow ? item.description : "Reveal sensitive image")
                .accessibilityHint(allow ? "Open full screen" : "")
                .tag(item.uri)
            }
        }
        #if os(iOS) || SKIP
        .tabViewStyle(.page(indexDisplayMode: .never))
        #endif
        .frame(height: height)
    }

    private var commands: ImageActionCommands {
        ImageActionCommands(save: save, session: session, nav: nav)
    }

    @ViewBuilder private var actionsMenu: some View {
        let menu = Menu {
            ForEach(ImageAction.allCases.filter { $0 != .create }, id: \.self) { action in
                if action == .share {
                    ShareLink(item: commands.link) { Label(action.rawValue, systemImage: action.symbol) }
                } else {
                    let title = action == .report ? action.rawValue + "…" : action.rawValue
                    Button { runAction(action) } label: { Label(title, systemImage: action.symbol) }
                }
            }
            if session.viewer?.did != save.author.did {
                AccountSafetyActions(actor: save.author, action: $safetyAction)
            }
        } label: {
            Group {
                if actionBusy { ProgressView() }
                else { Image(systemName: "ellipsis") }
            }.frame(width: 44, height: 44)
                .foregroundStyle(CurrentsStyle.ink)
        }.accessibilityLabel("Image actions").disabled(actionBusy)

        #if !SKIP
        if #available(iOS 26, macOS 26, *) {
            menu.glassEffect(.regular.interactive(), in: Circle())
        } else {
            menu.background(.regularMaterial, in: Circle())
        }
        #else
        menu.background(CurrentsStyle.surface).clipShape(Circle())
        #endif
    }

    private func runAction(_ action: ImageAction) {
        if action == .create || action == .report || (action == .hide && session.viewer == nil) {
            sheetAction = action
            panel = "Actions"
            return
        }
        guard !actionBusy else { return }
        let commands = commands
        actionBusy = true
        Task {
            defer { actionBusy = false }
            do { try await commands.perform(action) }
            catch { actionProblem = session.message(for: error) }
        }
    }

    private var otherCollections: some View {
        Button { showsCollections = true } label: {
            HStack(spacing: 10) {
                Label("In other collections", systemImage: "rectangle.stack")
                Spacer()
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold))
                    .foregroundStyle(.secondary).accessibilityHidden(true)
            }
            .font(.subheadline)
            .padding(.horizontal, 16)
            .frame(minHeight: 52)
            .background(CurrentsStyle.surface)
            .clipShape(RoundedRectangle(cornerRadius: 16))
        }.buttonStyle(.plain)
    }

    private func openSelectedCollection() {
        guard let collectionToOpen else { return }
        self.collectionToOpen = nil
        nav.openCollection(collectionToOpen)
    }

}

struct ImageCollections: View {
    let uri: String
    var embedded = false
    let open: (CollectionItem) -> Void
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var items: [CollectionItem] = []
    @State private var loading = true
    @State private var problem: String?
    @State private var favouriteProblem: String?
    @State private var needsSignIn = false
    @State private var cursor: String?

    var body: some View {
        Group {
            if embedded { VStack(alignment: .leading, spacing: 4) { rows } }
            else { List { rows }.listStyle(.plain) }
        }
        .task(id: uri) { await load() }
    }

    @ViewBuilder private var rows: some View {
        if let favouriteProblem {
            VStack(alignment: .leading, spacing: 8) {
                Text(favouriteProblem)
                if needsSignIn { NavigationLink("Sign in again") { SignInView() } }
            }
        }
        if loading && items.isEmpty { ProgressView("Loading collections") }
        else if let problem {
            Text(problem)
            Button("Try again") { Task { await load(more: cursor != nil) } }
        } else if items.isEmpty && cursor == nil {
            Text("No other collections yet.").foregroundStyle(.secondary)
        }
        ForEach(items) { item in
            HStack(spacing: 8) {
                collectionRow(item)
                if let viewer = session.viewer, let author = item.author, viewer.did != author.did {
                    favouriteButton(item, viewerDID: viewer.did)
                }
            }
        }
        if cursor != nil && problem == nil {
            Button("Show more collections") { Task { await load(more: true) } }.disabled(loading)
        }
    }

    private func collectionRow(_ item: CollectionItem) -> some View {
        Button { open(item) } label: {
            HStack(spacing: 12) {
                CollectionThumbnail(item: item, prefs: session.prefs)
                VStack(alignment: .leading, spacing: 3) {
                    Text(item.name).lineLimit(2)
                    if let author = item.author {
                        Text(author.displayName ?? author.handle).font(.footnote).foregroundStyle(.secondary)
                    }
                }
            }
            .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
            #if !SKIP
            .contentShape(Rectangle())
            #endif
        }.buttonStyle(.plain)
            .accessibilityLabel(item.name)
            .accessibilityValue(item.author?.displayName ?? item.author?.handle ?? "")
    }

    private func favouriteButton(_ item: CollectionItem, viewerDID: String) -> some View {
        let isFavourite = nav.favouriteURI(for: item) != nil
        let changing = nav.changingFavourites.contains(item.uri)
        return Button {
            Task { await toggleFavourite(item, viewerDID: viewerDID) }
        } label: {
            Group {
                if changing { ProgressView() }
                else { Image(systemName: isFavourite ? "star.fill" : "star") }
            }.frame(width: 44, height: 44)
                #if !SKIP
                .contentShape(Rectangle())
                #endif
        }
        .buttonStyle(.plain)
        .disabled(changing || (!isFavourite && (item.cid ?? "").isEmpty))
        .accessibilityLabel(isFavourite ? "Remove \(item.name) from favourites" : "Add \(item.name) to favourites")
    }

    private func load(more: Bool = false) async {
        loading = true
        problem = nil
        defer { loading = false }
        do {
            var query = [URLQueryItem(name: "uri", value: uri)]
            if more, let cursor { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let data = try await session.api.request("/xrpc/is.currents.feed.getImageCollections", query: query, reload: true)
            try Task.checkCancellation()
            let page = try JSONDecoder().decode(CollectionsPage.self, from: data)
            let viewerDID = session.viewer?.did
            let others = page.collections.filter { item in
                !embedded || (item.author?.did ?? String(item.uri.split(separator: "/").dropFirst().first ?? "")) != viewerDID
            }
            if more {
                let seen = Set(items.map { $0.uri })
                items.append(contentsOf: others.filter { !seen.contains($0.uri) })
            } else {
                items = others
            }
            cursor = page.cursor?.isEmpty == true ? nil : page.cursor
            nav.reconcileFavourites(with: page.collections)
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }

    private func toggleFavourite(_ item: CollectionItem, viewerDID: String) async {
        guard session.viewer?.did == viewerDID, !nav.changingFavourites.contains(item.uri) else { return }
        favouriteProblem = nil
        needsSignIn = false
        do {
            try await nav.toggleFavourite(item, session: session)
        } catch {
            guard session.viewer?.did == viewerDID else { return }
            if case APIError.scopeMissing = error { needsSignIn = true }
            favouriteProblem = session.message(for: error)
        }
    }
}

struct ImageFocus: View {
    let save: Save
    let reveal: Bool
    @Environment(\.dismiss) private var dismiss
    @State private var zoom: CGFloat = 1
    @State private var base: CGFloat = 1
    @State private var offset = CGSize.zero
    @State private var start = CGSize.zero
    var body: some View {
        ZStack(alignment: .topTrailing) {
            Color.black.ignoresSafeArea()
            MediaTile(save: save, width: 2048, ratio: save.content.aspect, reveal: reveal)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .scaleEffect(zoom).offset(offset)
                .gesture(MagnifyGesture().onChanged { value in
                    zoom = max(1.0, min(6.0, base * value.magnification))
                }.onEnded { _ in
                    base = zoom
                    if zoom == 1.0 { offset = .zero; start = .zero }
                })
                .simultaneousGesture(DragGesture().onChanged { value in
                    if zoom > 1.0 { offset = CGSize(width: start.width + value.translation.width, height: start.height + value.translation.height) }
                }.onEnded { _ in start = offset })
                .accessibilityLabel(save.description)
            HStack {
                Button(zoom == 1.0 ? "Zoom in" : "Reset zoom") {
                    zoom = zoom == 1.0 ? 2.0 : 1.0; base = zoom; offset = .zero; start = .zero
                }
                Button("Close") { dismiss() }
            }.padding().foregroundStyle(.white).background(Color.black.opacity(0.7)).clipShape(Capsule())
        }
    }
}
