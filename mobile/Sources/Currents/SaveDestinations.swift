import SwiftUI

// Mirrors the selector on the web: last-used destination and parent, pinned, then recent.
// The per-image suggestion is promoted only in the root of the mobile save sheet.
func orderedDestinations(_ items: [CollectionItem], parent: String?, last: String?, suggestion: String?) -> [CollectionItem] {
    let group = items.filter { ($0.parentUri ?? "") == (parent ?? "") }.sorted { a, b in
        if (a.viewer?.pinned == true) != (b.viewer?.pinned == true) { return a.viewer?.pinned == true }
        let left = max(a.lastSavedAt ?? "", a.createdAt ?? "")
        let right = max(b.lastSavedAt ?? "", b.createdAt ?? "")
        return left > right
    }
    let remembered = items.first { $0.uri == last }
    var priority: [String] = []
    if parent == nil {
        if let suggestion { priority.append(suggestion) }
        if let remembered {
            priority.append(remembered.uri)
            if let root = remembered.parentUri { priority.append(root) }
        }
    } else if let remembered, remembered.parentUri == parent { priority.append(remembered.uri) }
    var seen: Set<String> = []
    var result: [CollectionItem] = []
    for uri in priority {
        if !seen.contains(uri), let item = items.first(where: { $0.uri == uri }) {
            result.append(item)
            seen.insert(uri)
        }
    }
    for item in group where !seen.contains(item.uri) { result.append(item) }
    return result
}

struct SaveDestinationRow: View {
    let title: String
    let subtitle: String
    let item: CollectionItem?
    let avatar: Actor?
    let saved: Bool
    let opensSections: Bool
    let prefs: Moderation
    var actionHint: String? = nil
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                if let avatar { ActorAvatar(actor: avatar, size: 44) }
                else { CollectionThumbnail(item: item, prefs: prefs) }
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.body).fontWeight(.medium)
                    Text(subtitle).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                if saved { Image(systemName: "checkmark").accessibilityHidden(true) }
                if opensSections { Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary) }
            }.padding(.vertical, 4).frame(maxWidth: .infinity, minHeight: 52, alignment: .leading)
            #if !SKIP
            .contentShape(Rectangle())
            #endif
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityValue(saved ? subtitle + ", saved" : subtitle)
        .accessibilityHint(opensSections ? "Show destinations" : actionHint ?? (saved ? "Remove this save" : "Save here"))
    }
}

struct CollectionThumbnail: View {
    let item: CollectionItem?
    let prefs: Moderation
    var size: CGFloat = 44

    var body: some View {
        let preview = item?.previews?.first { prefs.visibility(labels: $0.labels ?? []) != "hide" }
        CurrentsStyle.muted
            .frame(width: size, height: size)
            .overlay {
                if let preview, prefs.visibility(labels: preview.labels ?? []) == "show" {
                    AsyncImage(url: ImageContent.url(preview.url, width: 128)) { image in
                        image.resizable().scaledToFill()
                    } placeholder: { Color.clear }
                } else {
                    Image(systemName: preview == nil ? "folder" : "eye.slash")
                        .foregroundStyle(.secondary)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: size / 5.5))
            .accessibilityHidden(true)
    }
}
