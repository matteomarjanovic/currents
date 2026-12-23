import SwiftUI
#if os(iOS)
import UIKit
import Photos
#endif

enum SaveSheetMode { case grid, actions, destinations }

struct OrganizeImageActions {
    let source: String?
    let sourceName: String?
    let select: () -> Void
    let findSimilar: () -> Void
}

struct ImageActions: View {
    let save: Save
    let mode: SaveSheetMode
    private let closeSheet: (() -> Void)?
    private let initialAction: ImageAction?
    private let organize: OrganizeImageActions?
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var destinationQuery = ""
    @State private var steps: [String] = []
    @State private var items: [CollectionItem] = []
    @State private var last: String?
    @State private var suggestion: String?
    @State private var loading = true
    @State private var loadFailed = false
    @State private var busy = false
    @State private var savingDestination: String?
    @State private var error: String?
    @State private var keepOpenAfterSaving = false
    @State private var removalPreference = "ask"
    @State private var pendingRemoval: Save.Membership?
    @State private var confirmRemoval = false
    @State private var reason = ""
    @State private var reasonType = "sexual"
    #if os(iOS)
    @State private var detent = PresentationDetent.medium
    #endif
    @ScaledMetric(relativeTo: Font.TextStyle.caption) private var actionWidth: CGFloat = 70
    @ScaledMetric(relativeTo: Font.TextStyle.caption) private var captionHeight: CGFloat = 36

    init(save: Save, mode: SaveSheetMode, closeSheet: (() -> Void)? = nil,
         initialAction: ImageAction? = nil, organize: OrganizeImageActions? = nil) {
        self.save = save
        self.mode = mode
        self.closeSheet = closeSheet
        self.initialAction = initialAction
        self.organize = organize
    }

    private struct SavePreference: Decodable {
        let saveSuggestionMode: String
        let lastSaveRemovalAction: String?
    }
    private struct Suggestions: Decodable { let suggestions: [String: String] }
    private struct Report: Encodable { let reasonType: String; let reason: String; let subject: [String: String] }

    private var commands: ImageActionCommands {
        ImageActionCommands(save: save, session: session, nav: nav)
    }

    var body: some View {
        #if SKIP
        if let closeSheet {
            ComposeView { context in
                SaveActionSheet(context, busy: busy, close: closeSheet, content: AnyView(sheet))
            }
        } else { sheet }
        #else
        sheet
        #endif
    }

    private func finish() {
        if let closeSheet { closeSheet() } else { dismiss() }
    }

    private var sheet: some View {
        NavigationStack(path: $steps) {
            Group {
                if let organize { organizeList(organize) }
                else { list(parent: nil) }
            }
                .navigationTitle(organize != nil || mode == .actions ? "Image actions" : mode == .grid ? "Quick actions" : "Save to")
                .inlineTitle()
                .navigationDestination(for: String.self) { step in
                    if step == "login" { SignInView().navigationTitle("Log in") }
                    else if step == "report" { reportForm }
                    else if step == "copy" || step == "move" {
                        list(parent: nil).navigationTitle(step == "copy" ? "Copy to collection" : "Move to collection").inlineTitle()
                    }
                    else if step == "create" {
                        NewCollectionView(api: session.api, message: { session.message(for: $0) }, saveAfterCreating: true) { item in
                            nav.newCollections[item.uri] = item
                            items.append(item)
                            suggestion = item.uri
                            steps = []
                            select(item)
                        }
                    } else if let parent = items.first(where: { $0.uri == step }) {
                        list(parent: parent).navigationTitle(parent.name).inlineTitle()
                    }
                }
        }
        .alert("This image is only saved in this collection", isPresented: $confirmRemoval, presenting: pendingRemoval) { membership in
            Button("Move to Profile") { remove(membership, moveToProfile: true) }
            Button("Delete permanently", role: .destructive) { remove(membership, moveToProfile: false) }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("Keep it in Profile (Unsorted) or delete it from your library.")
        }
        .interactiveDismissDisabled(busy)
        #if os(iOS)
        .presentationDetents([.medium, .large], selection: $detent)
        .presentationContentInteraction(.resizes)
        .presentationDragIndicator(.visible)
        #endif
        .task {
            if let initialAction, steps.isEmpty { run(initialAction) }
            await load()
        }
    }

    private var removableMemberships: [Save.Membership] {
        guard let organize, let viewer = session.viewer else { return [] }
        let ownedPrefix = "at://\(viewer.did)/is.currents.feed.save/"
        return nav.memberships(for: save).filter {
            $0.saveUri.hasPrefix(ownedPrefix) && (organize.source == nil || $0.collectionUri == organize.source)
        }
    }

    private var moveSource: Save.Membership? {
        guard organize?.source != nil else { return nil }
        let memberships = removableMemberships
        return memberships.first(where: { $0.saveUri == save.uri }) ?? memberships.first
    }

    private func organizeList(_ actions: OrganizeImageActions) -> some View {
        List {
            Section {
                Button {
                    finish()
                    actions.select()
                } label: {
                    Label("Select", systemImage: "checkmark.square")
                }.accessibilityIdentifier("organizeImageSelect")
                Button {
                    finish()
                    actions.findSimilar()
                } label: {
                    Label("Find similar in library", systemImage: "sparkles")
                }
            }
            Section {
                Button { steps.append("copy") } label: {
                    Label("Copy to collection", systemImage: "folder.badge.plus")
                }
                if moveSource != nil {
                    Button { steps.append("move") } label: {
                        Label("Move to collection", systemImage: "folder")
                    }.disabled(loading || loadFailed)
                }
                Button { run(.copyImage) } label: { Label("Copy image", systemImage: ImageAction.copyImage.symbol) }
                Button { run(.copyLink) } label: { Label("Copy link", systemImage: ImageAction.copyLink.symbol) }
                Button { run(.download) } label: { Label("Download", systemImage: ImageAction.download.symbol) }
            }
            if !removableMemberships.isEmpty {
                Section {
                    ForEach(removableMemberships, id: \.saveUri) { membership in
                        let uri = membership.collectionUri
                        let name = uri.isEmpty ? "Profile (Unsorted)" : uri == actions.source ? actions.sourceName ?? "collection"
                            : items.first(where: { $0.uri == uri })?.name ?? "collection"
                        Button(role: .destructive) { prepareRemoval(membership) } label: {
                            Label {
                                Text("Remove from \(name)")
                            } icon: {
                                Image(systemName: "trash").foregroundStyle(.red)
                            }
                        }.disabled(loading || loadFailed)
                    }
                }
            }
            if busy { ProgressView("Please wait") }
            if let error { Text(error) }
            if loadFailed { Button("Try again") { Task { await load() } } }
        }
        .disabled(busy)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Close") { finish() }.disabled(busy) }
        }
    }

    private var sectionCounts: [String: Int] {
        var counts: [String: Int] = [:]
        for item in items {
            if let parent = item.parentUri { counts[parent] = (counts[parent] ?? 0) + 1 }
        }
        return counts
    }

    private func list(parent: CollectionItem?) -> some View {
        let children = sectionCounts
        let term = destinationQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        let results = orderedDestinations(items, parent: parent?.uri, last: last, suggestion: suggestion, matching: term)
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 6) {
                if term.isEmpty && organize == nil && parent == nil && mode != .destinations {
                    actionPages
                }
                if let error { Text(error).font(.callout).padding(.horizontal, 4) }
                if mode != .actions {
                    if let actor = session.viewer {
                        if loading { ProgressView("Loading collections").padding() }
                        else if loadFailed { Button("Reload collections") { Task { await load() } } }
                        else {
                            if term.isEmpty && organize == nil && parent == nil && mode == .grid && nav.mode == .explore {
                                Text("Save in…")
                                    .font(.headline.weight(.bold))
                                    .foregroundStyle(CurrentsStyle.ink.opacity(0.55))
                                    .padding(.top, -12)
                                    .padding(.bottom, 5)
                                    .accessibilityAddTraits(.isHeader)
                            }
                            if !term.isEmpty {
                                if results.isEmpty { Text("No matching collections.").foregroundStyle(.secondary) }
                            } else if let parent {
                                destinationRow(parent, title: "Whole collection", children: 0)
                            } else if canChooseDestination("") {
                                SaveDestinationRow(title: "Profile", subtitle: "Public · Unsorted", item: nil,
                                    avatar: actor, saved: nav.destinations(for: save).contains(""),
                                    opensSections: false, prefs: session.prefs, saving: savingDestination == "", actionHint: destinationActionHint,
                                    action: { select(nil) })
                            }
                            ForEach(results) { item in
                                let count = max(item.sectionCount ?? 0, children[item.uri] ?? 0)
                                if count > 0 || canChooseDestination(item.uri) {
                                    destinationRow(item, title: parent == nil ? destinationName(item, among: items) : item.name,
                                                   children: count)
                                }
                            }
                        }
                    } else { Button("Log in to save") { steps.append("login") }.frame(minHeight: 48) }
                }
                if busy && savingDestination == nil { ProgressView("Please wait").padding(4) }
            }.padding(.horizontal, 16).padding(.bottom, 16).disabled(busy)
        }
        .modifier(DestinationSearch(enabled: mode != .actions, query: $destinationQuery, sections: parent != nil))
        .onChange(of: steps) { _, _ in destinationQuery = "" }
        .toolbar {
            ToolbarItem(placement: .confirmationAction) { Button("Done") { finish() }.disabled(busy) }
        }
    }

    private func destinationRow(_ item: CollectionItem, title: String, children: Int) -> some View {
        let count = children == 1 ? "1 section" : "\(children) sections"
        let saved = nav.destinations(for: save).contains(item.uri)
        return SaveDestinationRow(title: title, subtitle: children > 0 ? "Public · " + count : "Public",
            item: item, avatar: nil, saved: saved,
            opensSections: children > 0, prefs: session.prefs, query: destinationQuery, saving: savingDestination == item.uri, actionHint: destinationActionHint) {
                if children > 0 { steps.append(item.uri) } else { select(item) }
            }.disabled(children == 0 && !canChooseDestination(item.uri))
    }

    private var destinationActionHint: String? {
        if steps.first == "move" { return "Move here" }
        return nil
    }

    private func canChooseDestination(_ uri: String) -> Bool {
        steps.first != "move" || uri != organize?.source
    }

    private func prepareRemoval(_ membership: Save.Membership) {
        let others = nav.memberships(for: save).contains { $0.saveUri != membership.saveUri }
        if membership.collectionUri.isEmpty || others || removalPreference == "delete" {
            remove(membership, moveToProfile: false)
        } else if removalPreference == "move-to-profile" {
            remove(membership, moveToProfile: true)
        } else {
            pendingRemoval = membership
            confirmRemoval = true
        }
    }

    private func select(_ item: CollectionItem?) {
        let uri = item?.uri ?? ""
        if organize != nil {
            transfer(to: uri)
            return
        }
        let memberships = nav.memberships(for: save)
        if let existing = memberships.first(where: { $0.collectionUri == uri }) {
            prepareRemoval(existing)
            return
        }
        let key = save.content.blobCid ?? save.uri
        guard !busy, let viewer = session.viewer, nav.savesInFlight.insert(key).inserted else { return }
        let closesAfterSelection = !keepOpenAfterSaving
        perform(savingTo: uri) {
            defer { nav.savesInFlight.remove(key) }
            let source = nav.removedSaveURIs.contains(save.uri) ? memberships.first?.saveUri : save.uri
            guard let source else { throw AppProblem(message: "This image’s original save was removed.") }

            async let request = session.api.resave(source, destination: uri)
            if closesAfterSelection {
                try? await Task.sleep(nanoseconds: 450_000_000)
                finish()
            }
            do {
                let membership = try await request
                guard session.viewer?.did == viewer.did else { return }
                nav.didSave(save, membership: membership, viewer: viewer)
                nav.saveNotice = SaveNotice(message: "Image saved", success: true)
            } catch {
                guard session.viewer?.did == viewer.did else { return }
                if closesAfterSelection {
                    nav.saveNotice = SaveNotice(message: session.message(for: error), success: false)
                } else {
                    throw error
                }
            }
        }
    }

    private func transfer(to uri: String) {
        guard canChooseDestination(uri), let viewer = session.viewer else { return }
        let moving = steps.first == "move"
        if !moving, let existing = nav.memberships(for: save).first(where: { $0.collectionUri == uri }) {
            prepareRemoval(existing)
            return
        }
        let source = moving ? moveSource : nil
        guard !moving || source != nil else { return }
        perform {
            if !nav.destinations(for: save).contains(uri) {
                let sourceURI = source?.saveUri ?? save.uri
                let availableURI = nav.removedSaveURIs.contains(sourceURI) ? nav.memberships(for: save).first?.saveUri : sourceURI
                guard let availableURI else { throw AppProblem(message: "This image’s original save was removed.") }
                let copy = try await session.api.resave(availableURI, destination: uri)
                nav.didSave(save, membership: copy, viewer: viewer)
            }
            if let source {
                try await session.api.removeSave(source.saveUri, viewerDID: viewer.did)
                nav.didRemove(saveURI: source.saveUri)
                finish()
            }
        }
    }

    private func remove(_ membership: Save.Membership, moveToProfile: Bool) {
        perform {
            try await commands.remove(membership, moveToProfile: moveToProfile)
            if organize != nil && steps.isEmpty { finish() }
        }
    }

    private func load() async {
        guard let viewer = session.viewer else { loading = false; return }
        loading = true
        defer { loading = false }
        do {
            let indexed = try await session.api.collections(viewer.did)
            items = nav.mergeNewCollections(with: indexed)
            last = UserDefaults.standard.string(forKey: "lastCollection." + viewer.did)
            if let data = try? await session.api.request("/xrpc/is.currents.feed.getSaves",
                    query: [URLQueryItem(name: "uris", value: save.uri)]),
               let result = try? JSONDecoder().decode(SavesPage.self, from: data),
               let current = result.saves.first(where: { $0.uri == save.uri }) { nav.refreshDestinations(current) }
            let prefs = try? await session.api.request("/api/preferences")
            let preference = prefs.flatMap { try? JSONDecoder().decode(SavePreference.self, from: $0) }
            let suggestionMode = preference?.saveSuggestionMode ?? "recommended-then-last-used"
            removalPreference = preference?.lastSaveRemovalAction ?? "ask"
            loadFailed = false
            error = nil
            if organize != nil { return }
            keepOpenAfterSaving = !nav.memberships(for: save).isEmpty
            suggestion = last
            if suggestionMode == "recommended-then-last-used" && nav.mode == .explore, let recent = nav.exploreDestination {
                suggestion = recent
            } else if suggestionMode != "last-used" {
                let body = try JSONEncoder().encode(["saveUris": [save.uri]])
                if let data = try? await session.api.request("/api/save-suggestions", method: "POST", body: body, type: "application/json"),
                   let response = try? JSONDecoder().decode(Suggestions.self, from: data) { suggestion = response.suggestions[save.uri] ?? last }
            }
        } catch {
            if !Task.isCancelled { loadFailed = true; self.error = session.message(for: error) }
        }
    }

    private var actionPages: some View {
        GeometryReader { geometry in
            let actions = Array(ImageAction.allCases)
            let perPage = max(1, Int(geometry.size.width / actionWidth))
            let pages = (actions.count + perPage - 1) / perPage
            TabView {
                ForEach(0..<pages, id: \.self) { page in
                    HStack(alignment: .top, spacing: 0) {
                        ForEach(Array(actions.dropFirst(page * perPage).prefix(perPage)), id: \.self) { action in
                            if action == .share {
                                ShareLink(item: commands.link) { actionLabel(action) }.accessibilityLabel(action.rawValue)
                            }
                            else {
                                Button { run(action) } label: { actionLabel(action) }
                                    .accessibilityLabel(action.rawValue)
                                    .disabled(action == .create && session.viewer != nil && (loading || loadFailed))
                            }
                        }
                    }.saveSheetButtonStyle().frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top).padding(.top, 6)
                }
            }
            #if os(iOS) || SKIP
            .tabViewStyle(.page(indexDisplayMode: pages > 1 ? .always : .never))
            #endif
            #if os(iOS)
            .indexViewStyle(.page(backgroundDisplayMode: .always))
            #endif
        }.frame(height: 82 + captionHeight)
    }

    private func actionLabel(_ action: ImageAction) -> some View {
        VStack(spacing: 5) {
            Image(systemName: action.symbol).font(.title2.weight(.medium))
                .frame(minHeight: 34)
                .accessibilityHidden(true)
            Text(action.rawValue).font(.caption).multilineTextAlignment(.center)
        }.frame(width: actionWidth).frame(minHeight: 60, alignment: .top)
        #if !SKIP
        .contentShape(Rectangle())
        #endif
    }

    private func run(_ action: ImageAction) {
        if action == .hide && session.viewer == nil {
            steps.append("login")
            return
        }
        switch action {
        case .create, .report:
            #if os(iOS)
            detent = action == .create ? .medium : .large
            #endif
            let step = action == .create ? "create" : "report"
            steps.append(session.viewer == nil ? "login" : step)
        case .share:
            break
        default:
            perform {
                try await commands.perform(action)
                finish()
            }
        }
    }

    private var reportForm: some View {
        Form {
            Picker("Reason", selection: $reasonType) {
                Text("Sexual content").tag("sexual")
                Text("Violent or graphic content").tag("violence")
                Text("Flag as AI-generated").tag("ai-generated")
                Text("Other").tag("other")
            }
            TextField("Explain why you are reporting this image", text: $reason)
            if let error { Text(error) }
        }.disabled(busy).navigationTitle("Report image").inlineTitle()
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") { perform { try await report() } }
                        .sheetConfirmationStyle().disabled(busy)
                }
            }
    }

    private func report() async throws {
        let body = Report(reasonType: reasonType, reason: reason,
                          subject: ["$type": "com.atproto.repo.strongRef", "uri": save.uri, "cid": ""])
        _ = try await session.api.request("/xrpc/com.atproto.moderation.createReport", method: "POST",
                                          body: try JSONEncoder().encode(body), type: "application/json")
        finish()
    }

    private func perform(savingTo destination: String? = nil, _ action: @escaping () async throws -> Void) {
        guard !busy else { return }
        error = nil
        savingDestination = destination
        busy = true
        Task {
            defer {
                savingDestination = nil
                busy = false
            }
            do { try await action() } catch { self.error = session.message(for: error) }
        }
    }
}

enum ImageAction: String, CaseIterable {
    case create = "New collection", download = "Download", copyImage = "Copy image", share = "Share"
    case copyLink = "Copy link", hide = "Hide from feed", report = "Report"

    var symbol: String {
        switch self {
        case .create: return "plus"
        case .download: return "arrow.down.to.line"
        case .copyImage: return "doc.on.doc"
        case .share: return "square.and.arrow.up"
        case .copyLink: return "link"
        case .hide: return "eye.slash"
        case .report: return "flag"
        }
    }
}

@MainActor
struct ImageActionCommands {
    let save: Save
    let session: Session
    let nav: MobileNavigation

    var link: URL {
        CurrentsAPI.address("/profile/\(save.author.handle)/save/" + String(save.uri.split(separator: "/").last ?? ""))
    }

    func remove(_ membership: Save.Membership, moveToProfile: Bool) async throws {
        guard let viewer = session.viewer else { return }
        // Keep a copy before removing the only collection membership.
        if moveToProfile && !nav.destinations(for: save).contains("") {
            let moved = try await session.api.resave(membership.saveUri, destination: "")
            nav.didSave(save, membership: moved, viewer: viewer)
        }
        try await session.api.removeSave(membership.saveUri, viewerDID: viewer.did)
        nav.didRemove(saveURI: membership.saveUri)
    }

    func perform(_ action: ImageAction) async throws {
        switch action {
        case .download: try await exportImage(copy: false)
        case .copyImage: try await exportImage(copy: true)
        case .copyLink:
            #if os(iOS)
            UIPasteboard.general.string = link.absoluteString
            #elseif SKIP
            copyPublicLink(link.absoluteString)
            #endif
        case .hide:
            let body = try JSONEncoder().encode(["uri": save.uri])
            _ = try await session.api.request("/api/feed/hidden", method: "POST", body: body, type: "application/json")
            nav.hidden.insert(save.content.blobCid ?? save.uri)
        case .create, .share, .report:
            break
        }
    }

    private func exportImage(copy: Bool) async throws {
        guard let raw = save.content.imageUrl, let url = URL(string: raw), url.scheme == "https" else {
            throw AppProblem(message: "This image is unavailable.")
        }
        let (data, response) = try await URLSession.shared.data(from: url)
        guard let http = response as? HTTPURLResponse, http.statusCode == 200,
              let mime = http.mimeType, mime.hasPrefix("image/") else { throw AppProblem(message: "Could not download the image.") }
        #if os(iOS)
        if copy {
            guard let image = UIImage(data: data) else { throw AppProblem(message: "Could not copy this image.") }
            UIPasteboard.general.image = image
        } else {
            try await PHPhotoLibrary.shared().performChanges {
                PHAssetCreationRequest.forAsset().addResource(with: .photo, data: data, options: nil)
            }
        }
        #elseif SKIP
        try exportPublicImage(data, mime, copy)
        #endif
    }
}

private struct DestinationSearch: ViewModifier {
    let enabled: Bool
    @Binding var query: String
    let sections: Bool

    func body(content: Content) -> some View {
        if enabled {
            content.searchable(text: $query, prompt: sections ? "Filter sections" : "Filter collections")
        } else { content }
    }
}
