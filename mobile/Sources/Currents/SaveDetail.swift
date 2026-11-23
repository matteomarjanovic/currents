import SwiftUI

struct SaveDetail: View {
    let key: String
    let run: ImageRun
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var current: String
    @State private var revealed = false
    @State private var focus = false
    @State private var panel = ""
    @State private var added: [String] = []
    @State private var expanded = false
    @State private var history = false
    @State private var scrollVersion = 0

    init(key: String, run: ImageRun) {
        self.key = key
        self.run = run
        _current = State(initialValue: run.selected.uri)
    }

    private var save: Save { run.images.first { $0.uri == current } ?? run.selected }

    var body: some View {
        GeometryReader { geometry in
            ZStack(alignment: .top) {
                CurrentsStyle.wash.ignoresSafeArea()
                Gallery(endpoint: "getRelatedSaves", query: [URLQueryItem(name: "uri", value: current)],
                        empty: "", header: AnyView(header(width: geometry.size.width, height: geometry.size.height)))
                    .id(current + String(scrollVersion))
                PageHeader(home: { nav.home() }, back: { if nav.path.last == key { nav.path.removeLast() } }, historyKey: key)
                if history { historyOverlay }
                else { VStack { Spacer(); HStack { Spacer(); historyButton } }
                    .padding(.horizontal, 12).padding(.bottom, 24) }
            }
        }
        .mobilePage()
        .onChange(of: current) { _, _ in
            revealed = false
            expanded = false
            added = []
            if var entry = nav.runs[key] { entry.selected = save; nav.runs[key] = entry }
        }
        .sheet(isPresented: Binding(get: { !panel.isEmpty }, set: { if !$0 { panel = "" } })) {
            NavigationStack {
                if panel == "Actions" { ImageActions(save: save, quickSave: false) }
                else if session.viewer == nil { SignInView().navigationTitle("Log in") }
                else {
                    DestinationView(existing: (save.viewer?.saves ?? []).map { $0.collectionUri } + added) { item in
                        try await session.api.resave(current, destination: item?.uri ?? "")
                        nav.remember(item?.uri, viewer: session.viewer)
                        added.append(item?.uri ?? "")
                        panel = ""
                    }
                }
            }
        }
        #if os(macOS)
        .sheet(isPresented: $focus) { ImageFocus(save: save, reveal: revealed) }
        #else
        .fullScreenCover(isPresented: $focus) { ImageFocus(save: save, reveal: revealed) }
        #endif
    }

    private func header(width: CGFloat, height: CGFloat) -> some View {
        let usableHeight = max(180.0, height - 303)
        let imageHeight = (width - 16) / save.content.aspect
        let stageHeight = save.content.aspect < 1.0 / 3.0 ? max(usableHeight, imageHeight) : usableHeight
        return VStack(alignment: .leading, spacing: 16) {
            Color.clear.frame(height: 52).accessibilityHidden(true)
            TabView(selection: $current) {
                ForEach(run.images) { item in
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
            .frame(height: stageHeight)
            if let note = save.text, !note.isEmpty { Text(note) }
            HStack {
                if let source = save.originUrl, let url = URL(string: source),
                   ["https", "http"].contains(url.scheme ?? ""), let host = url.host {
                    Link(destination: url) { Label("Source: \(host)", systemImage: "arrow.up.right.square") }
                        .font(CurrentsStyle.font(14))
                }
                Spacer()
                Button { panel = "Actions" } label: {
                    Image(systemName: "ellipsis").frame(width: 32, height: 32)
                        .background(CurrentsStyle.paper).clipShape(Circle()).frame(width: 48, height: 48)
                }.accessibilityLabel("Image actions")
            }.foregroundStyle(CurrentsStyle.subtle)
            if let credit = save.content.attribution?.credit { Text("Credit: \(credit)").font(.footnote) }
            if let license = save.content.attribution?.license { Text("License: \(license)").font(.footnote) }
            DisclosureGroup("In other collections", isExpanded: $expanded) {
                if expanded { ImageCollections(uri: current) }
            }.font(CurrentsStyle.font(14)).padding(16)
                .overlay { RoundedRectangle(cornerRadius: 16).stroke(CurrentsStyle.subtle.opacity(0.22)) }
            HStack {
                Spacer()
                Button { panel = "Save" } label: {
                    SolidPill(title: added.isEmpty && (save.viewer?.saves ?? []).isEmpty ? "Save" : "Saved")
                }.buttonStyle(.plain).frame(minHeight: 48)
                Spacer()
            }.padding(.vertical, 8)
            Text("Related").font(CurrentsStyle.font(18, relativeTo: .headline)).fontWeight(.medium)
                .accessibilityAddTraits(.isHeader).padding(.bottom, 12)
        }
    }

    private var historyOverlay: some View {
        ZStack(alignment: .bottomTrailing) {
            Color.black.opacity(0.45).ignoresSafeArea().onTapGesture { history = false }
            VStack(alignment: .trailing, spacing: 12) {
                ScrollView {
                    VStack(spacing: 10) {
                        ForEach(nav.path.filter { nav.runs[$0] != nil }, id: \.self) { id in
                            if let item = nav.runs[id]?.selected {
                                Button {
                                    history = false
                                    if id == key { scrollVersion += 1 }
                                    else if let index = nav.path.firstIndex(of: id) { nav.path = Array(nav.path.prefix(index + 1)) }
                                } label: {
                                    MediaTile(save: item, width: 160, ratio: item.content.aspect, reveal: false)
                                        .scaledToFit().frame(width: 72, height: 88)
                                        .padding(2).background(CurrentsStyle.paper).clipShape(RoundedRectangle(cornerRadius: 6))
                                }.accessibilityLabel(session.prefs.visibility(item) == "blur" ? "Sensitive image" : item.description)
                            }
                        }
                    }.padding(4)
                }.frame(width: 86, height: min(440.0, CGFloat(nav.path.count) * 108))
                Button { history = false } label: {
                    Image(systemName: "xmark").frame(width: 48, height: 48)
                        .background(CurrentsStyle.paper).clipShape(Circle())
                }.accessibilityLabel("Close image history")
            }.padding(12)
        }
    }

    private var historyButton: some View {
        Button { history = true } label: {
            MediaTile(save: save, width: 160, ratio: save.content.aspect, reveal: false)
                .frame(width: 32, height: 42).padding(2).background(CurrentsStyle.paper)
                .rotationEffect(.degrees(-6)).shadow(radius: 2).frame(width: 48, height: 48)
        }.buttonStyle(.plain).accessibilityLabel("Image history")
    }
}

struct ImageCollections: View {
    let uri: String
    @Environment(MobileNavigation.self) private var nav
    @Environment(Session.self) private var session
    @State private var items: [CollectionItem] = []
    @State private var status = "Loading…"
    var body: some View {
        VStack(alignment: .leading) {
            if items.isEmpty { Text(status).foregroundStyle(CurrentsStyle.subtle) }
            ForEach(items) { item in
                Button(item.name) { nav.openCollection(item) }.frame(minHeight: 44)
            }
        }.task(id: uri) {
            do {
                let data = try await session.api.request("/xrpc/is.currents.feed.getImageCollections",
                    query: [URLQueryItem(name: "uri", value: uri)])
                items = try JSONDecoder().decode(CollectionsPage.self, from: data).collections
                status = "No other collections yet."
            } catch { status = session.message(for: error) }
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
