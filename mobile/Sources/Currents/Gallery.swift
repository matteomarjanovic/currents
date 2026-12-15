import SwiftUI

private let masonrySpacing: CGFloat = 8

// The web frame uses a 3:4 fallback and limits exceptionally tall thumbnails to 2:1.
func masonryColumns(_ saves: [Save], width: CGFloat, count: Int) -> [[Save]] {
    let cardWidth = (width - CGFloat(count - 1) * masonrySpacing) / CGFloat(count)
    var result = Array(repeating: [Save](), count: count)
    var heights = Array(repeating: CGFloat(0), count: count)
    for save in saves {
        var lane = 0
        for index in heights.indices where heights[index] < heights[lane] { lane = index }
        result[lane].append(save)
        heights[lane] += cardWidth / max(0.5, save.content.aspect) + masonrySpacing
    }
    return result
}

struct Gallery: View {
    let endpoint: String
    let query: [URLQueryItem]
    let empty: String
    var header: AnyView? = nil
    var pinnedHeader: AnyView? = nil
    var horizontal = false
    var collectionSections: [CollectionItem]? = nil
    var refreshRevision = 0
    var refreshHeader: (() async -> Void)? = nil
    var updateCollection: ((CollectionItem) -> Void)? = nil
    var organizeCollection: CollectionItem? = nil
    var organizeOptions: AnyView? = nil
    var organizing = false
    var initialSelection: String? = nil
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var navigation
    @State private var saves: [Save] = []
    @State private var cursor: String?
    @State private var busy = false
    @State private var refreshing = false
    @State private var requestVersion = 0
    @State private var pageVersion = 0
    @State private var loaded = false
    @State private var expired = false
    @State private var problem: String?
    @State private var retryReset = true
    @State private var actions: Save?
    @State private var selecting = false
    @State private var selected: Set<String> = []
    @State private var bulkBusy = false
    #if SKIP
    @State private var sweepStart: Set<String> = []
    #endif

    var body: some View {
        let current = endpoint == "getLibrarySaves" ? saves.map { save in
            // All shows one tile per image. Keep the tile if another membership remains.
            guard navigation.removedSaveURIs.contains(save.uri),
                  let membership = navigation.memberships(for: save).first else { return save }
            return Save(uri: membership.saveUri, author: save.author, content: save.content, text: save.text,
                        originUrl: save.originUrl, labels: save.labels, viewer: save.viewer)
        } : saves
        let visible = current.filter { save in
            save.content.imageUrl != nil && session.prefs.visibility(save) != "hide" &&
            !navigation.removedSaveURIs.contains(save.uri) &&
            (endpoint != "getFeed" || !navigation.hidden.contains(save.content.blobCid ?? save.uri))
        }
        Group {
            if horizontal {
                ScrollView(.horizontal, showsIndicators: false) {
                    LazyHStack(spacing: 8) {
                        ForEach(visible) { save in tile(save, sequence: visible).frame(width: 108) }
                        if busy || cursor != nil || problem != nil || visible.isEmpty {
                            footer.frame(width: 160)
                        }
                    }.padding(.horizontal, 12)
                }
            } else {
                if organizing {
                    organizeLayout(visible)
                        .toolbar {
                            if !selecting && (organizeCollection != nil || endpoint == "getUnsortedSaves") {
                                ToolbarItem(placement: .primaryAction) { LibrarySearchButton() }
                            }
                            ToolbarItem(placement: .primaryAction) {
                                Button(selecting ? "Cancel" : "Select") {
                                    if selecting { selected.removeAll() }
                                    selecting.toggle()
                                }.disabled(bulkBusy || (!selecting && visible.isEmpty))
                            }
                            if !selecting, let organizeOptions {
                                #if SKIP
                                ToolbarItem(placement: .primaryAction) {
                                    organizeOptions.padding(.leading, 8)
                                }
                                #else
                                if #available(iOS 26, macOS 26, *) {
                                    ToolbarSpacer(.fixed, placement: .primaryAction)
                                    ToolbarItem(placement: .primaryAction) { organizeOptions }
                                } else {
                                    ToolbarItem(placement: .primaryAction) {
                                        organizeOptions.padding(.leading, 8)
                                    }
                                }
                                #endif
                            }
                        }
                        #if os(iOS) || SKIP
                        .toolbar(selecting ? Visibility.hidden : Visibility.automatic, for: .tabBar)
                        .navigationBarBackButtonHidden(selecting)
                        #endif
                } else {
                    verticalGallery(visible)
                }
            }
        }
        .overlay {
            if showsInitialProgress { CenteredProgress(title: "Loading images") }
        }
        .task {
            if !loaded {
                if let initialSelection {
                    selected = [initialSelection]
                    selecting = true
                }
                await load(reset: true)
            }
        }
        .onChange(of: refreshRevision) { _, _ in Task { await refresh() } }
        #if SKIP
        .overlay {
            if let save = actions {
                ImageActions(save: save, mode: SaveSheetMode.grid, closeSheet: { actions = nil }, organize: organizeActions(save))
            }
        }
        #else
        .sheet(item: $actions) { save in
            ImageActions(save: save, mode: SaveSheetMode.grid, organize: organizeActions(save))
        }
        #endif
    }

    private var organizeSource: String? {
        if let organizeCollection { return organizeCollection.uri }
        return endpoint == "getUnsortedSaves" ? "" : nil
    }

    private func organizeActions(_ save: Save) -> OrganizeImageActions? {
        guard organizing else { return nil }
        return OrganizeImageActions(source: organizeSource, sourceName: organizeCollection?.name, select: {
            if horizontal, let viewer = session.viewer {
                navigation.openUnsorted(viewer.did, selecting: save.uri)
            } else {
                selected = [save.uri]
                selecting = true
            }
        }, findSimilar: { navigation.openSimilarInLibrary(save) })
    }

    @ViewBuilder private func organizeLayout(_ visible: [Save]) -> some View {
        #if SKIP
        VStack(spacing: 0) {
            organizeGrid(visible)
            if selecting { selectionBar(visible) }
        }
        #else
        if #available(iOS 26, macOS 26, *) {
            organizeGrid(visible)
                .safeAreaBar(edge: .bottom, spacing: 0) {
                    if selecting { selectionBar(visible) }
                }
                .scrollEdgeEffectStyle(selecting ? .soft : nil, for: .bottom)
        } else {
            organizeGrid(visible).safeAreaInset(edge: .bottom, spacing: 0) {
                if selecting {
                    selectionBar(visible)
                        .background(.bar)
                }
            }
        }
        #endif
    }

    @ViewBuilder private func organizeGrid(_ visible: [Save]) -> some View {
        if !selecting && (organizeCollection == nil || navigation.organizeGridStyle == .masonry) {
            verticalGallery(visible)
        } else {
            squareGallery(visible)
        }
    }

    private func selectionBar(_ visible: [Save]) -> some View {
        OrganizeSelectionBar(source: organizeSource, saves: visible.filter { selected.contains($0.uri) },
                             loadedCount: visible.count, busy: $bulkBusy,
                             selectAll: { selected = Set(visible.map { $0.uri }) },
                             clear: { selected.removeAll() },
                             finish: { completed in
                                 for uri in completed { selected.remove(uri) }
                                 if selected.isEmpty { selecting = false }
                             }, reload: { await refresh() })
    }

    private func squareGallery(_ visible: [Save]) -> some View {
        GeometryReader { geometry in
            let count = max(3, Int(geometry.size.width / 115))
            let sections = collectionSections ?? []
            #if SKIP
            ComposeView { context in
                SquareGallery(context, columns: count, saves: visible, header: header,
                    sectionsTitle: sections.isEmpty ? nil : AnyView(LibrarySectionHeading(title: "Sections")),
                    sectionsRail: sections.isEmpty ? nil : AnyView(CollectionSectionRail(items: sections).disabled(selecting)),
                    savesTitle: collectionSections == nil ? nil : AnyView(LibrarySectionHeading(title: "Saves")), footer: AnyView(footer),
                    refreshing: refreshing, onRefresh: { if !bulkBusy { Task { await refresh() } } },
                    selecting: selecting && !bulkBusy, beginSweep: { sweepStart = selected },
                    sweep: { from, to in
                        let range = visible[min(from, to)...max(from, to)].map { $0.uri }
                        selected = sweepStart.contains(visible[from].uri)
                            ? sweepStart.subtracting(range) : sweepStart.union(range)
                    },
                    card: { save in AnyView(squareTile(save, sequence: visible)) })
            }
            #else
            RefreshableScrollView(refresh: { if !bulkBusy { await refresh() } }) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    if let header { header.padding(.horizontal, masonrySpacing) }
                    if !sections.isEmpty {
                        LibrarySectionHeading(title: "Sections")
                        CollectionSectionRail(items: sections).disabled(selecting).padding(.bottom, 12)
                    }
                    if collectionSections != nil { LibrarySectionHeading(title: "Saves") }
                    OrganizeSquareGrid(saves: visible, columns: count, width: geometry.size.width,
                                       selecting: selecting && !bulkBusy, selected: $selected) { save in
                        squareTile(save, sequence: visible)
                    }
                    footer
                }
            }
            #endif
        }
    }

    private func squareTile(_ save: Save, sequence: [Save]) -> some View {
        Group {
            if selecting {
                Button {
                    if selected.contains(save.uri) { selected.remove(save.uri) }
                    else { selected.insert(save.uri) }
                } label: {
                    MediaTile(save: save, width: 384, ratio: 1.0, reveal: false,
                              cornerRadius: 2.0, thumbnailAlignment: Alignment.center)
                        .overlay(alignment: .bottomTrailing) {
                            let checked = selected.contains(save.uri)
                            Image(systemName: checked ? "checkmark.circle.fill" : "circle")
                                .font(.system(size: 22, weight: .semibold))
                                .foregroundStyle(checked ? CurrentsStyle.ink : Color.white)
                                .background(checked ? CurrentsStyle.surface : Color.black.opacity(0.35))
                                .clipShape(Circle())
                                .padding(6)
                                .accessibilityHidden(true)
                        }
                        #if !SKIP
                        .contentShape([.interaction, .accessibility], Rectangle())
                        #endif
                }
                .buttonStyle(.plain)
                .disabled(bulkBusy)
                .accessibilityLabel(session.prefs.visibility(save) == "blur" ? "Sensitive image" : save.description)
                .accessibilityAddTraits(selected.contains(save.uri) ? AccessibilityTraits.isSelected : [])
                .accessibilityIdentifier("selectSaveTile")
            } else {
                tile(save, sequence: sequence, square: true,
                     preserveAspect: navigation.organizeGridStyle == .aspectRatio)
            }
        }
    }

    private func verticalGallery(_ visible: [Save]) -> some View {
        GeometryReader { geometry in
            let count = max(2, Int(geometry.size.width / 216))
            let sections = collectionSections ?? []
            #if SKIP
            ComposeView { context in
                StaggeredGallery(context, columns: count, spacing: masonrySpacing, saves: visible,
                    header: header, pinnedHeader: pinnedHeader, footer: AnyView(footer),
                    sectionsTitle: sections.isEmpty ? nil : AnyView(LibrarySectionHeading(title: "Sections")),
                    sectionsRail: sections.isEmpty ? nil : AnyView(CollectionSectionRail(items: sections)),
                    savesTitle: collectionSections == nil ? nil : AnyView(LibrarySectionHeading(title: "Saves")),
                    refreshing: refreshing, onRefresh: { Task { await refresh() } },
                    card: { save in AnyView(tile(save, sequence: visible)) })
            }
            #else
            let width = max(1.0, geometry.size.width - 2 * masonrySpacing)
            let columns = masonryColumns(visible, width: width, count: count)
            RefreshableScrollView(refresh: refresh, softTopEdge: endpoint == "getFeed" || pinnedHeader != nil) {
                LazyVStack(alignment: .leading, spacing: 0, pinnedViews: pinnedHeader == nil ? [] : [.sectionHeaders]) {
                    if let pinnedHeader {
                        heading
                        Section {
                            masonry(columns, sequence: visible).padding(.top, 12)
                            footer.padding(.horizontal, masonrySpacing)
                        } header: {
                            pinnedHeader
                        }
                    } else if collectionSections != nil {
                        if let header { header.padding(.horizontal, masonrySpacing) }
                        if !sections.isEmpty {
                            Section {
                                CollectionSectionRail(items: sections).padding(.bottom, 12)
                            } header: {
                                LibrarySectionHeading(title: "Sections")
                            }
                        }
                        Section {
                            masonry(columns, sequence: visible)
                            footer
                        } header: {
                            LibrarySectionHeading(title: "Saves")
                        }
                    } else {
                        heading.padding(.horizontal, masonrySpacing)
                        masonry(columns, sequence: visible)
                        footer.padding(.horizontal, masonrySpacing)
                    }
                }
            }
            #endif
        }
    }

    #if !SKIP
    private func masonry(_ columns: [[Save]], sequence: [Save]) -> some View {
        HStack(alignment: .top, spacing: masonrySpacing) {
            ForEach(columns.indices, id: \.self) { index in
                LazyVStack(spacing: masonrySpacing) {
                    ForEach(columns[index]) { save in tile(save, sequence: sequence) }
                }.frame(maxWidth: .infinity, alignment: .top)
            }
        }.padding(.horizontal, masonrySpacing)
    }
    #endif

    @ViewBuilder private var heading: some View {
        if let header { header }

    }

    private func tile(_ save: Save, sequence: [Save], square: Bool = false, preserveAspect: Bool = false) -> some View {
        Button {
            if actions == nil {
                let globalSearch = !organizing && (endpoint == "searchSaves" || endpoint == "searchSavesByColor")
                navigation.open(save, in: sequence, exploreStyle: endpoint == "getRelatedSaves" || globalSearch)
            }
        } label: {
            if preserveAspect {
                Color.clear.aspectRatio(1, contentMode: .fit).overlay {
                    MediaTile(save: save, width: 384, ratio: save.content.aspect,
                              reveal: false, cornerRadius: 2.0, thumbnailAlignment: Alignment.center)
                }
                #if !SKIP
                .contentShape([.interaction, .accessibility], Rectangle())
                #endif
            } else {
                MediaTile(save: save, width: square ? 384 : horizontal ? 240 : 480,
                          ratio: horizontal || square ? 1.0 : max(0.5, save.content.aspect),
                          reveal: false, cornerRadius: square ? 2.0 : (horizontal ? nil : 16.0),
                          thumbnailAlignment: square ? Alignment.center : Alignment.top)
                    #if !SKIP
                    .contentShape([.interaction, .accessibility], Rectangle())
                    #endif
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(session.prefs.visibility(save) == "blur" ? "Sensitive image" : save.description)
        .accessibilityIdentifier("saveTile")
        #if !SKIP
        .accessibilityAction(named: Text("Image actions")) { actions = save }
        #endif
        .simultaneousGesture(LongPressGesture(minimumDuration: 0.5).onEnded { _ in actions = save })
    }

    private var showsInitialProgress: Bool {
        !horizontal && (endpoint != "getRelatedSaves" || header == nil) && !loaded && !refreshing && problem == nil
    }

    private var footer: some View {
        VStack(spacing: 12) {
            if loaded && saves.isEmpty && problem == nil { Text(empty).foregroundStyle(CurrentsStyle.subtle) }
            if let problem {
                Text(problem)
                Button(expired ? "Refresh feed" : "Try again") {
                    Task { await load(reset: expired || retryReset, reload: expired || retryReset) }
                }
            } else if cursor != nil && !refreshing {
                ProgressView("Loading images")
            } else if busy && !refreshing && !showsInitialProgress { ProgressView("Loading images") }
        }.frame(maxWidth: .infinity).padding(.vertical, 12).padding(.bottom, 8)
        .task(id: "\(pageVersion):\(cursor ?? "")") { if cursor != nil && problem == nil { await load(reset: false) } }
    }

    private func refresh() async {
        guard !refreshing else { return }
        refreshing = true
        defer { refreshing = false }
        await load(reset: true, reload: true)
        if !Task.isCancelled, let refreshHeader { await refreshHeader() }
    }

    private func load(reset: Bool, reload: Bool = false) async {
        guard !busy || reload else { return }
        requestVersion += 1
        let version = requestVersion
        busy = true
        problem = nil
        defer { if requestVersion == version { busy = false } }
        do {
            let limit = horizontal ? 20 : endpoint == "getRelatedSaves" && reset ? 12 : 50
            let page = try await session.api.page(endpoint, query: query, cursor: reset ? nil : cursor, limit: limit, reload: reload)
            try Task.checkCancellation()
            guard requestVersion == version else { return }
            var seen = Set(reset ? [] : saves.map { $0.uri })
            var next: [Save] = reset ? [] : saves
            for save in page.saves where !seen.contains(save.uri) {
                seen.insert(save.uri)
                next.append(save)
            }
            saves = next
            cursor = page.cursor?.isEmpty == true ? nil : page.cursor
            loaded = true
            expired = false
            if reset {
                pageVersion += 1
                if let collection = page.collection, let updateCollection {
                    updateCollection(collection)
                }
            }
        } catch {
            guard !Task.isCancelled, requestVersion == version else { return }
            retryReset = reset
            if case APIError.expiredCursor = error { expired = true }
            problem = session.message(for: error)
        }
    }
}

struct MediaTile: View {
    let save: Save
    let width: Int
    let ratio: Double
    let reveal: Bool
    var cornerRadius: CGFloat? = nil
    var thumbnailAlignment: Alignment = .top
    @Environment(Session.self) private var session

    var body: some View {
        CurrentsStyle.muted
            .aspectRatio(ratio, contentMode: .fit)
            .overlay(alignment: width <= 480 ? thumbnailAlignment : .center) {
                if session.prefs.visibility(save) == "show" || (session.prefs.visibility(save) == "blur" && reveal) {
                    AsyncImage(url: save.content.url(width: width)) { phase in
                        if let image = phase.image {
                            image.resizable().aspectRatio(contentMode: width > 480 ? .fit : .fill)
                        } else if phase.error != nil {
                            Image(systemName: "photo").accessibilityLabel("Image unavailable")
                        } else { Color.clear }
                    }
                } else {
                    Label("Sensitive image", systemImage: "eye.slash").font(.caption).padding(8)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: cornerRadius ?? (width <= 480 ? 9.0 : 0.0)))
    }
}
