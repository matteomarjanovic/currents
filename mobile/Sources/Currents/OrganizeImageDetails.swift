import SwiftUI

struct OrganizeImageDetails: View {
    let save: Save
    let actionBusy: Bool
    let runAction: (ImageAction) -> Void
    let openDestinations: () -> Void
    let onEdit: (Save) -> Void

    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var collections: [CollectionItem] = []
    @State private var collectionProblem: String?
    @State private var edit: OrganizeImageEdit?
    @State private var removalProblem: String?
    @State private var removing = false
    @State private var pendingRemoval: Save.Membership?
    @State private var confirmsRemoval = false

    private struct Preferences: Decodable { let lastSaveRemovalAction: String? }

    private var ownsSave: Bool { session.viewer?.did == save.author.did }
    private var memberships: [Save.Membership] { nav.memberships(for: save) }
    private var attribution: ImageContent.Attribution? { save.viewer?.attribution ?? save.content.attribution }
    private var hasAttribution: Bool {
        [attribution?.credit, attribution?.license, attribution?.url].contains { !($0 ?? "").isEmpty }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            imageActions
            if let removalProblem { Text(removalProblem).font(.footnote) }
            paletteCard
            collectionsCard
            card("In other collections", symbol: "rectangle.stack") {
                ImageCollections(uri: save.uri, embedded: true) { nav.openCollection($0) }
            }
            if let note = save.text, !note.isEmpty {
                card("Notes", symbol: "note.text") { Text(note) }
            }
            if ownsSave || webURL(save.originUrl) != nil {
                card("Source URL", symbol: "link", editor: ownsSave ? .webSource : nil,
                     hasValue: !(save.originUrl ?? "").isEmpty) {
                    if let source = webURL(save.originUrl), let host = source.host {
                        Link(destination: source) { Label(host, systemImage: "arrow.up.right") }
                    } else {
                        Text("No source URL recorded.").foregroundStyle(.secondary)
                    }
                }
            }
            if save.originAtprotoRef != nil || ownsSave {
                card("AT Protocol source", symbol: "link", editor: ownsSave ? OrganizeImageEdit.source : nil,
                     hasValue: save.originAtprotoRef != nil) {
                    if let origin = save.originAtprotoRef {
                        Text("Record URI").fontWeight(.medium)
                        Text(origin.uri).foregroundStyle(.secondary)
                        Text("Record CID").fontWeight(.medium)
                        Text(origin.cid).foregroundStyle(.secondary)
                    } else {
                        Text("No AT Protocol source recorded.").foregroundStyle(.secondary)
                    }
                }
            }
            attributionCard
            moderationCard
            infoCard
            if ownsSave || !(save.content.alt ?? "").isEmpty {
                card("Alt text", symbol: "text.alignleft", editor: ownsSave ? OrganizeImageEdit.alt : nil,
                     hasValue: !(save.content.alt ?? "").isEmpty) {
                    if let alt = save.content.alt, !alt.isEmpty { Text(alt) }
                    else { Text("Describe the image for people using a screen reader.").foregroundStyle(.secondary) }
                }
            }
        }
        .task(id: session.viewer?.did ?? "") { await loadCollections() }
        .sheet(item: $edit) { field in
            NavigationStack { OrganizeImageEditor(save: save, field: field, onSave: onEdit) }
            #if os(iOS) && !SKIP
            .presentationDetents([.medium, .large])
            .presentationContentInteraction(.resizes)
            .presentationDragIndicator(.visible)
            #endif
        }
        .alert("This image is only saved in this collection", isPresented: $confirmsRemoval, presenting: pendingRemoval) { membership in
            Button("Move to Profile") { Task { await remove(membership, moveToProfile: true) } }
            Button("Delete permanently", role: .destructive) { Task { await remove(membership, moveToProfile: false) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("Keep it in Profile (Unsorted) or delete it from your library.")
        }
    }

    private var imageActions: some View {
        HStack(spacing: 8) {
            Button {
                nav.openSimilarInLibrary(save)
            } label: {
                Label("Find similar in library", systemImage: "sparkles")
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 5)
                    .frame(maxWidth: .infinity, minHeight: 34)
                    .background(CurrentsStyle.muted, in: Capsule())
                    .frame(minHeight: 44)
                    #if !SKIP
                    .contentShape(Rectangle())
                    #endif
            }.buttonStyle(.plain)
            ForEach([ImageAction.copyImage, ImageAction.copyLink, ImageAction.download], id: \.self) { action in
                Button { runAction(action) } label: {
                    Image(systemName: action.symbol).frame(width: 44, height: 44)
                        .background(CurrentsStyle.surface, in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(action.rawValue)
                .disabled(actionBusy)
            }
        }.font(.subheadline)
    }

    @ViewBuilder private var paletteCard: some View {
        let palette = (save.content.palette ?? [save.content.dominantColor].compactMap { $0 })
            .filter { $0.hasPrefix("#") && $0.count == 7 }
        if !palette.isEmpty {
            card("Palette", symbol: "paintpalette") {
                HStack(spacing: 2) {
                    ForEach(0..<palette.count) { index in
                        let hex = palette[index]
                        Menu {
                            Button("Find in Explore") { nav.openColorResults(hex, inLibrary: false) }
                            Button("Find in library") { nav.openColorResults(hex, inLibrary: true) }
                        } label: {
                            RoundedRectangle(cornerRadius: 6).fill(colorFromHex(hex))
                                .frame(maxWidth: .infinity, minHeight: 44, maxHeight: 44)
                        }.accessibilityLabel("Search for color \(hex)")
                    }
                }
            }
        }
    }

    private var collectionsCard: some View {
        card("In your collections", symbol: "folder") {
            ForEach(memberships, id: \.saveUri) { membership in
                let item = collections.first { $0.uri == membership.collectionUri }
                let name = membership.collectionUri.isEmpty ? "Unsorted" :
                    item.map { destinationName($0, among: collections) } ?? "Collection"
                HStack(spacing: 8) {
                    Button {
                        if let item { nav.openCollection(item) }
                        else if membership.collectionUri.isEmpty, let viewer = session.viewer { nav.openUnsorted(viewer.did) }
                    } label: {
                        HStack(spacing: 8) {
                            CollectionThumbnail(item: item, prefs: session.prefs, size: 32)
                            Text(name)
                            Spacer(minLength: 0)
                        }.frame(minHeight: 44)
                    }
                    .buttonStyle(.plain)
                    .disabled(item == nil && !membership.collectionUri.isEmpty)
                    Button(role: .destructive) {
                        Task { await remove(membership) }
                    } label: {
                        Image(systemName: "trash").foregroundStyle(Color.red).frame(width: 44, height: 44)
                    }
                    .buttonStyle(.plain)
                    .disabled(removing)
                    .accessibilityLabel("Remove from \(name)")
                }
            }
            if let collectionProblem {
                Text(collectionProblem).foregroundStyle(.secondary)
                Button("Retry loading collections") { Task { await loadCollections() } }
            }
            Button(action: openDestinations) { Label("Save to collection", systemImage: "plus") }
                .frame(minHeight: 44)
        }
    }

    @ViewBuilder private var attributionCard: some View {
        let canEdit = save.content.blobCid != nil && !memberships.isEmpty
        if hasAttribution || canEdit {
            card("Attribution", symbol: "info.circle", editor: canEdit ? OrganizeImageEdit.attribution : nil,
                 hasValue: hasAttribution) {
                if let credit = attribution?.credit, !credit.isEmpty { Text("Credit: \(credit)") }
                if let license = attribution?.license, !license.isEmpty { Text("License: \(license)") }
                if let url = webURL(attribution?.url) { Link("Attribution link", destination: url) }
                if !hasAttribution {
                    Text("Credit applies to your copies of this image.").foregroundStyle(.secondary)
                }
            }
        }
    }

    private var moderationCard: some View {
        let canEdit = ownsSave && save.resaveOf == nil && save.content.imageUrl != nil
        let labels = Array(Set(save.labels?.map { $0.val } ?? [])).sorted()
        return card("Moderation", symbol: "shield", editor: canEdit ? OrganizeImageEdit.labels : nil) {
            if !labels.isEmpty {
                Text(labels.joined(separator: ", ")).foregroundStyle(.secondary)
            } else if canEdit {
                Text("Flag sensitive or AI-generated content.").foregroundStyle(.secondary)
            }
            if !canEdit { Button("Report image") { runAction(.report) }.frame(minHeight: 44) }
        }
    }

    private var infoCard: some View {
        card("Info", symbol: "info.circle") {
            if let width = save.content.width, let height = save.content.height, width > 0, height > 0 {
                LabeledContent("Dimensions", value: "\(width) × \(height)")
            }
            LabeledContent("Saved by", value: "@\(save.author.handle)")
            if let raw = save.createdAt, let date = ISO8601DateFormatter().date(from: raw) {
                LabeledContent("Saved on", value: DateFormatter.localizedString(from: date, dateStyle: .medium, timeStyle: .none))
            }
        }
    }

    private func card<Content: View>(_ title: String, symbol: String, editor: OrganizeImageEdit? = nil,
                                    hasValue: Bool = false, @ViewBuilder content: () -> Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 16)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Label(title, systemImage: symbol).font(.headline).accessibilityAddTraits(.isHeader)
                if let editor {
                    Spacer(minLength: 0)
                    Button(editor == .labels ? "Add labels" : hasValue ? "Edit" : "Add") { edit = editor }
                        .frame(minHeight: 44)
                        .accessibilityLabel(editor == .labels ? "Add labels" : "\(hasValue ? "Edit" : "Add") \(title)")
                }
            }
            content()
        }
        .font(.subheadline)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
        .background(CurrentsStyle.surface, in: shape)
        .overlay { shape.strokeBorder(CurrentsStyle.ink.opacity(0.10)).allowsHitTesting(false) }
    }

    private func loadCollections() async {
        guard let viewer = session.viewer else { return }
        collectionProblem = nil
        do {
            let indexed = try await session.api.collections(viewer.did)
            try Task.checkCancellation()
            collections = nav.mergeNewCollections(with: indexed)
        } catch { if !Task.isCancelled { collectionProblem = session.message(for: error) } }
    }

    private func remove(_ membership: Save.Membership, moveToProfile: Bool? = nil) async {
        guard !removing else { return }
        removing = true
        removalProblem = nil
        defer { removing = false }
        do {
            var keep = moveToProfile ?? false
            if moveToProfile == nil, !membership.collectionUri.isEmpty,
               !memberships.contains(where: { $0.saveUri != membership.saveUri }) {
                let data = try await session.api.request("/api/preferences")
                let preference = try JSONDecoder().decode(Preferences.self, from: data).lastSaveRemovalAction
                if preference == "move-to-profile" { keep = true }
                else if preference != "delete" {
                    pendingRemoval = membership
                    confirmsRemoval = true
                    return
                }
            }
            try await ImageActionCommands(save: save, session: session, nav: nav).remove(membership, moveToProfile: keep)
        } catch { removalProblem = session.message(for: error) }
    }

    private func webURL(_ raw: String?) -> URL? {
        guard let raw, let url = URL(string: raw), ["http", "https"].contains(url.scheme?.lowercased() ?? ""), url.host != nil else { return nil }
        return url
    }
}
