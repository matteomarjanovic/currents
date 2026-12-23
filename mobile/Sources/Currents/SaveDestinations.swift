import SwiftUI

// Mirrors the selector on the web: last-used destination and parent, pinned, then recent.
// The per-image suggestion is promoted only in the root of the mobile save sheet.
func orderedDestinations(_ items: [CollectionItem], parent: String?, last: String?, suggestion: String?,
                         matching query: String = "") -> [CollectionItem] {
    let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
    if !term.isEmpty {
        return items.filter { (parent == nil || $0.parentUri == parent) && $0.name.localizedCaseInsensitiveContains(term) }
    }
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

extension View {
    @ViewBuilder func saveSheetButtonStyle() -> some View {
        #if os(iOS) && !SKIP
        buttonStyle(SaveSheetTapStyle())
        #else
        buttonStyle(.plain)
        #endif
    }
}

#if os(iOS) && !SKIP
private struct SaveSheetTapStyle: PrimitiveButtonStyle {
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        // Wait for a completed tap so a press that becomes a sheet drag can't activate a row.
        configuration.label
            .opacity(isEnabled ? 1 : 0.4)
            .onTapGesture {
                if isEnabled { configuration.trigger() }
            }
    }
}
#endif

func collectionMatch(_ title: String, _ query: String) -> Text {
    #if SKIP
    return Text(title)
    #else
    let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !term.isEmpty else { return Text(title) }
    var text = AttributedString(title)
    var start = text.startIndex
    while let match = text[start...].range(of: term, options: .caseInsensitive) {
        text[match].backgroundColor = Color.yellow.opacity(0.35)
        start = match.upperBound
    }
    return Text(text)
    #endif
}

struct SaveDestinationRow: View {
    let title: String
    let subtitle: String
    let item: CollectionItem?
    let avatar: Actor?
    let saved: Bool
    let opensSections: Bool
    let prefs: Moderation
    var query = ""
    var saving = false
    var actionHint: String? = nil
    #if !SKIP
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    #endif
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                if let avatar { ActorAvatar(actor: avatar, size: 44) }
                else { CollectionThumbnail(item: item, prefs: prefs) }
                VStack(alignment: .leading, spacing: 2) {
                    collectionMatch(title, query).font(.body).fontWeight(.medium)
                    Text(subtitle).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Color.clear.frame(width: 20, height: 20).accessibilityHidden(true)
                if opensSections { Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary) }
            }.padding(.vertical, 4).frame(maxWidth: .infinity, minHeight: 52, alignment: .leading)
            #if !SKIP
            .contentShape(Rectangle())
            #endif
        }
        .saveSheetButtonStyle()
        .overlay(alignment: .trailing) {
            Group {
                if saved || saving { Image(systemName: "checkmark").transition(.opacity) }
            }
            .frame(width: 20, height: 20)
            .padding(.trailing, opensSections ? 20.0 : 0.0)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            #if !SKIP
            .animation(reduceMotion ? nil : .easeInOut(duration: 0.18), value: saved || saving)
            #endif
        }
        .accessibilityLabel(title)
        .accessibilityValue(saved ? subtitle + ", saved" : saving ? subtitle + ", saving" : subtitle)
        .accessibilityHint(opensSections ? "Show destinations" : actionHint ?? (saved ? "Remove this save" : "Save here"))
    }
}

struct CollectionThumbnail: View {
    let item: CollectionItem?
    let prefs: Moderation
    var size: CGFloat = 44

    var body: some View {
        let preview = item?.previews?.first { prefs.visibility(labels: $0.moderationLabels) != "hide" }
        CurrentsStyle.muted
            .frame(width: size, height: size)
            .overlay {
                if let preview, prefs.visibility(labels: preview.moderationLabels) == "show" {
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

struct ActorAvatar: View {
    let actor: Actor
    let size: CGFloat
    var body: some View {
        ZStack {
            CurrentsStyle.muted
            if let raw = actor.avatar, let url = URL(string: raw), url.scheme == "https" {
                AsyncImage(url: url) { phase in
                    if let image = phase.image { image.resizable().scaledToFill() }
                    else { Image(systemName: "person.fill").foregroundStyle(.secondary) }
                }
            } else { Image(systemName: "person.fill").foregroundStyle(.secondary) }
        }.frame(width: size, height: size).clipShape(Circle()).accessibilityHidden(true)
    }
}
