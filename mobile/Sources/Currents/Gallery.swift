import SwiftUI

// The web frame uses a 3:4 fallback and limits exceptionally tall thumbnails to 2:1.
func masonryColumns(_ saves: [Save], width: CGFloat, count: Int) -> [[Save]] {
    let gap: CGFloat = 16
    let cardWidth = (width - CGFloat(count - 1) * gap) / CGFloat(count)
    var result = Array(repeating: [Save](), count: count)
    var heights = Array(repeating: CGFloat(0), count: count)
    for save in saves {
        var lane = 0
        for index in heights.indices where heights[index] < heights[lane] { lane = index }
        result[lane].append(save)
        heights[lane] += cardWidth / max(0.5, save.content.aspect) + gap
    }
    return result
}

struct Gallery: View {
    let endpoint: String
    let query: [URLQueryItem]
    let empty: String
    var header: AnyView? = nil
    var onScrollDirection: ((Bool) -> Void)? = nil
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var navigation
    @State private var saves: [Save] = []
    @State private var cursor: String?
    @State private var busy = false
    @State private var loaded = false
    @State private var expired = false
    @State private var problem: String?
    @State private var actions: Save?

    var body: some View {
        let visible = saves.filter { save in
            save.content.imageUrl != nil && session.prefs.visibility(save) != "hide" &&
            !navigation.removedSaveURIs.contains(save.uri) &&
            (endpoint != "getFeed" || !navigation.hidden.contains(save.content.blobCid ?? save.uri))
        }
        GeometryReader { geometry in
            let width = max(1.0, geometry.size.width - 16)
            let count = max(2, Int((width + 16) / 216))
            #if SKIP
            ComposeView { context in
                StaggeredGallery(context, columns: count, saves: visible,
                    header: AnyView(heading), footer: AnyView(footer),
                    onScrollDirection: onScrollDirection, card: { save in AnyView(tile(save, sequence: visible)) })
            }
            #else
            let columns = masonryColumns(visible, width: width, count: count)
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    heading
                    HStack(alignment: .top, spacing: 16) {
                        ForEach(0..<count, id: \.self) { index in
                            LazyVStack(spacing: 16) {
                                ForEach(columns[index]) { save in tile(save, sequence: visible) }
                            }.frame(maxWidth: .infinity, alignment: .top)
                        }
                    }
                    footer
                }.padding(.horizontal, 8)
            }.modifier(FeedScrollObserver(changed: onScrollDirection))
                .refreshable { await load(reset: true) }
            #endif
        }
        .task { if !loaded { await load(reset: true) } }
        #if SKIP
        .overlay {
            if let save = actions {
                ImageActions(save: save, mode: SaveSheetMode.grid, closeSheet: { actions = nil })
            }
        }
        #else
        .sheet(item: $actions) { save in
            ImageActions(save: save, mode: SaveSheetMode.grid)
        }
        #endif
    }

    @ViewBuilder private var heading: some View {
        if let header { header }

    }

    private func tile(_ save: Save, sequence: [Save]) -> some View {
        Button {
            if actions == nil { navigation.open(save, in: sequence) }
        } label: {
            MediaTile(save: save, width: 480, ratio: max(0.5, save.content.aspect), reveal: false)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(session.prefs.visibility(save) == "blur" ? "Sensitive image" : save.description)
        .accessibilityIdentifier("saveTile")
        #if !SKIP
        .accessibilityAction(named: Text("Image actions")) { actions = save }
        #endif
        .simultaneousGesture(LongPressGesture(minimumDuration: 0.5).onEnded { _ in actions = save })
    }

    private var footer: some View {
        VStack(spacing: 12) {
            if loaded && saves.isEmpty && problem == nil { Text(empty).foregroundStyle(CurrentsStyle.subtle) }
            if let problem {
                Text(problem)
                Button(expired ? "Refresh feed" : "Try again") { Task { await load(reset: expired || !loaded) } }
            } else if cursor != nil {
                ProgressView("Loading images")
            } else if busy { ProgressView("Loading images") }
        }.frame(maxWidth: .infinity).padding(.vertical, 12).padding(.bottom, 8)
        .task(id: cursor ?? "") { if cursor != nil && problem == nil { await load(reset: false) } }
    }

    private func load(reset: Bool) async {
        guard !busy else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            let limit = endpoint == "getRelatedSaves" && reset ? 12 : 50
            let page = try await session.api.page(endpoint, query: query, cursor: reset ? nil : cursor, limit: limit)
            try Task.checkCancellation()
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
        } catch {
            if Task.isCancelled { return }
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
    @Environment(Session.self) private var session

    var body: some View {
        CurrentsStyle.muted
            .aspectRatio(ratio, contentMode: .fit)
            .overlay(alignment: width <= 480 ? .top : .center) {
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
            .clipShape(RoundedRectangle(cornerRadius: width <= 480 ? 9.0 : 0.0))
    }
}

#if !SKIP
private struct FeedScrollObserver: ViewModifier {
    let changed: ((Bool) -> Void)?

    private struct Reading: Equatable {
        let band: Int
        let viewport: Int
        let topInset: Int
    }

    @ViewBuilder func body(content: Content) -> some View {
        if let changed {
            if #available(iOS 18, macOS 15, *) {
                content.onScrollGeometryChange(for: Reading.self) { geometry in
                    let y = max(0, geometry.contentOffset.y + geometry.contentInsets.top)
                    return Reading(band: Int(y / 24), viewport: Int(geometry.containerSize.height),
                                   topInset: Int(geometry.contentInsets.top))
                } action: { old, new in
                    // Showing the system toolbar changes the viewport and its inset.
                    // That layout transition must not be interpreted as a reverse scroll.
                    guard old.viewport == new.viewport, old.topInset == new.topInset, old.band != new.band else { return }
                    changed(new.band < old.band)
                }
            } else {
                content.simultaneousGesture(DragGesture(minimumDistance: 20).onChanged { drag in
                    if abs(drag.translation.height) > abs(drag.translation.width) { changed(drag.translation.height > 0) }
                })
            }
        } else { content }
    }
}
#endif
