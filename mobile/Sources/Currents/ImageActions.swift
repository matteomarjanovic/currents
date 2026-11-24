import SwiftUI
#if os(iOS)
import UIKit
import Photos
#endif

enum SaveSheetMode { case grid, actions, destinations }

struct ImageActions: View {
    let save: Save
    let mode: SaveSheetMode
    private let closeSheet: (() -> Void)?
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var steps: [String] = []
    @State private var items: [CollectionItem] = []
    @State private var last: String?
    @State private var suggestion: String?
    @State private var loading = true
    @State private var loadFailed = false
    @State private var busy = false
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

    init(save: Save, mode: SaveSheetMode, closeSheet: (() -> Void)? = nil) {
        self.save = save
        self.mode = mode
        self.closeSheet = closeSheet
    }

    private struct SavePreference: Decodable {
        let saveSuggestionMode: String
        let lastSaveRemovalAction: String?
    }
    private struct Suggestions: Decodable { let suggestions: [String: String] }
    private struct Report: Encodable { let reasonType: String; let reason: String; let subject: [String: String] }

    private var link: URL {
        CurrentsAPI.address("/profile/\(save.author.handle)/save/" + String(save.uri.split(separator: "/").last ?? ""))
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
            list(parent: nil)
                .navigationTitle(mode == .grid ? "Quick actions" : mode == .actions ? "Image actions" : "Save to")
                .inlineTitle()
                .navigationDestination(for: String.self) { step in
                    if step == "login" { SignInView().navigationTitle("Log in") }
                    else if step == "report" { reportForm }
                    else if step == "create" {
                        NewCollectionView(items: items, saveAfterCreating: true) { item in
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
        .task { await load() }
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
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 6) {
                if parent == nil && mode != .destinations {
                    actionPages
                    if mode != .actions { Divider().padding(.vertical, 4) }
                }
                if let error { Text(error).font(.callout).padding(.horizontal, 4) }
                if mode != .actions {
                    if let actor = session.viewer {
                        if loading { ProgressView("Loading collections").padding() }
                        else if loadFailed { Button("Reload collections") { Task { await load() } } }
                        else {
                            if let parent {
                                destinationRow(parent, title: "Whole collection", children: 0)
                            } else {
                                SaveDestinationRow(title: "Profile", subtitle: "Public · Unsorted", item: nil,
                                    avatar: actor, saved: nav.destinations(for: save).contains(""),
                                    opensSections: false, prefs: session.prefs, action: { select(nil) })
                            }
                            ForEach(orderedDestinations(items, parent: parent?.uri, last: last, suggestion: suggestion)) { item in
                                destinationRow(item, title: parent == nil ? destinationName(item, among: items) : item.name,
                                               children: max(item.sectionCount ?? 0, children[item.uri] ?? 0))
                            }
                        }
                    } else { Button("Log in to save") { steps.append("login") }.frame(minHeight: 48) }
                }
                if busy { ProgressView("Please wait").padding(4) }
            }.padding(.horizontal, 16).padding(.bottom, 16).disabled(busy)
        }
        .toolbar {
            ToolbarItem(placement: .confirmationAction) { Button("Done") { finish() }.disabled(busy) }
        }
    }

    private func destinationRow(_ item: CollectionItem, title: String, children: Int) -> some View {
        let count = children == 1 ? "1 section" : "\(children) sections"
        return SaveDestinationRow(title: title, subtitle: children > 0 ? "Public · " + count : "Public",
            item: item, avatar: nil, saved: nav.destinations(for: save).contains(item.uri),
            opensSections: children > 0, prefs: session.prefs) {
                if children > 0 { steps.append(item.uri) } else { select(item) }
            }
    }

    private func select(_ item: CollectionItem?) {
        let uri = item?.uri ?? ""
        let memberships = nav.memberships(for: save)
        if let existing = memberships.first(where: { $0.collectionUri == uri }) {
            if uri.isEmpty || memberships.count > 1 || removalPreference == "delete" {
                remove(existing, moveToProfile: false)
            } else if removalPreference == "move-to-profile" {
                remove(existing, moveToProfile: true)
            } else {
                pendingRemoval = existing
                confirmRemoval = true
            }
            return
        }
        perform {
            let source = nav.removedSaveURIs.contains(save.uri) ? memberships.first?.saveUri : save.uri
            guard let source else { throw AppProblem(message: "This image’s original save was removed.") }
            let membership = try await session.api.resave(source, destination: uri)
            nav.didSave(save, membership: membership, viewer: session.viewer)
            if !keepOpenAfterSaving { finish() }
        }
    }

    private func remove(_ membership: Save.Membership, moveToProfile: Bool) {
        guard let viewer = session.viewer else { return }
        perform {
            // Keep a copy before removing the only collection membership.
            if moveToProfile {
                let moved = try await session.api.resave(membership.saveUri, destination: "")
                nav.didSave(save, membership: moved, viewer: viewer)
            }
            try await session.api.removeSave(membership.saveUri, viewerDID: viewer.did)
            nav.didRemove(saveURI: membership.saveUri)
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
            keepOpenAfterSaving = !nav.memberships(for: save).isEmpty
            suggestion = last
            if suggestionMode == "recommended-then-last-used" && nav.mode == .explore, let recent = nav.exploreDestination {
                suggestion = recent
            } else if suggestionMode != "last-used" {
                let body = try JSONEncoder().encode(["saveUris": [save.uri]])
                if let data = try? await session.api.request("/api/save-suggestions", method: "POST", body: body, type: "application/json"),
                   let response = try? JSONDecoder().decode(Suggestions.self, from: data) { suggestion = response.suggestions[save.uri] ?? last }
            }
            loadFailed = false
            error = nil
        } catch {
            if !Task.isCancelled { loadFailed = true; self.error = session.message(for: error) }
        }
    }

    private enum Action: String, CaseIterable {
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

    private var actionPages: some View {
        GeometryReader { geometry in
            let actions = Array(Action.allCases)
            let perPage = max(1, Int(geometry.size.width / actionWidth))
            let pages = (actions.count + perPage - 1) / perPage
            TabView {
                ForEach(0..<pages, id: \.self) { page in
                    HStack(alignment: .top, spacing: 0) {
                        ForEach(Array(actions.dropFirst(page * perPage).prefix(perPage)), id: \.self) { action in
                            if action == .share {
                                ShareLink(item: link) { actionLabel(action) }.accessibilityLabel(action.rawValue)
                            }
                            else {
                                Button { run(action) } label: { actionLabel(action) }
                                    .accessibilityLabel(action.rawValue)
                                    .disabled(action == .create && session.viewer != nil && (loading || loadFailed))
                            }
                        }
                    }.buttonStyle(.plain).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top).padding(.top, 6)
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

    private func actionLabel(_ action: Action) -> some View {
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

    private func run(_ action: Action) {
        switch action {
        case .create, .report:
            #if os(iOS)
            detent = .large
            #endif
            let step = action == .create ? "create" : "report"
            steps.append(session.viewer == nil ? "login" : step)
        case .download: perform { try await media(copy: false) }
        case .copyImage: perform { try await media(copy: true) }
        case .copyLink:
            #if os(iOS)
            UIPasteboard.general.string = link.absoluteString
            #elseif SKIP
            copyPublicLink(link.absoluteString)
            #endif
            finish()
        case .hide:
            guard session.viewer != nil else { steps.append("login"); return }
            perform {
                let body = try JSONEncoder().encode(["uri": save.uri])
                _ = try await session.api.request("/api/feed/hidden", method: "POST", body: body, type: "application/json")
                nav.hidden.insert(save.content.blobCid ?? save.uri)
                finish()
            }
        case .share: break // ShareLink owns the system presentation.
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
            Button("Submit report") { perform { try await report() } }
            if let error { Text(error) }
        }.disabled(busy).navigationTitle("Report image")
    }

    private func report() async throws {
        let body = Report(reasonType: reasonType, reason: reason,
                          subject: ["$type": "com.atproto.repo.strongRef", "uri": save.uri, "cid": ""])
        _ = try await session.api.request("/xrpc/com.atproto.moderation.createReport", method: "POST",
                                          body: try JSONEncoder().encode(body), type: "application/json")
        finish()
    }

    private func perform(_ action: @escaping () async throws -> Void) {
        guard !busy else { return }
        error = nil
        busy = true
        Task {
            defer { busy = false }
            do { try await action() } catch { self.error = session.message(for: error) }
        }
    }

    private func media(copy: Bool) async throws {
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
        finish()
    }
}
