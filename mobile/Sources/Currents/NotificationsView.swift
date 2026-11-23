import SwiftUI

struct NotificationsView: View {
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var tab = "Activity"

    var body: some View {
        VStack(spacing: 8) {
            Picker("Notifications", selection: $tab) {
                Text("Activity").tag("Activity")
                Text("Moderation").tag("Moderation")
            }.pickerStyle(.segmented).padding(.horizontal)
            if tab == "Activity" {
                ActivityNotifications { actor in
                    dismiss()
                    nav.openProfile(actor)
                }
            } else { ModerationNotifications() }
        }
        .navigationTitle("Notifications")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } } }
    }
}

private struct ActivityNotifications: View {
    let open: (Actor) -> Void
    init(open: @escaping (Actor) -> Void) { self.open = open }
    @Environment(Session.self) private var session
    @State private var items: [Actor] = []
    @State private var cursor: String?
    @State private var busy = true
    @State private var problem: String?
    private struct Page: Decodable {
        let items: [Actor]?
        let cursor: String?
        let unseenCount: Int
    }

    var body: some View {
        List {
            ForEach(items, id: \.did) { actor in
                Button { open(actor) } label: {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(actor.displayName ?? actor.handle).fontWeight(.medium)
                        Text("@\(actor.handle) followed you").foregroundStyle(CurrentsStyle.subtle)
                    }.frame(minHeight: 48)
                }
            }
            if busy { ProgressView("Loading activity") }
            else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else if cursor != nil { Button("Load more") { Task { await load() } } }
            else if items.isEmpty { Text("When someone follows you, they’ll appear here.") }
        }.task { await load() }
    }

    private func load() async {
        busy = true
        defer { busy = false }
        do {
            var query = [URLQueryItem(name: "limit", value: "30")]
            if let cursor { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let data = try await session.api.request("/api/me/social", query: query)
            let page = try JSONDecoder().decode(Page.self, from: data)
            try Task.checkCancellation()
            let first = cursor == nil
            let seen = Set(items.map { $0.did })
            items.append(contentsOf: (page.items ?? []).filter { !seen.contains($0.did) })
            cursor = page.cursor
            problem = nil
            if first && page.unseenCount > 0 { _ = try? await session.api.request("/api/me/social/seen", method: "POST") }
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }
}

private struct ModerationNotifications: View {
    init() {}
    @Environment(Session.self) private var session
    @State private var notices: [Notice] = []
    @State private var revealed: Set<Int> = []
    @State private var busy = true
    @State private var problem: String?

    private struct Page: Decodable { let items: [Notice]? }
    private struct Notice: Decodable, Identifiable {
        let id: Int
        let source: String
        let subjectUri: String
        let previewUrl: String?
        let labelVal: String?
        let category: String?
        let disputed: Bool?

        var title: String {
            switch labelVal ?? category {
            case "porn": return "Sexually explicit content"
            case "sexual": return "Sexual content"
            case "nudity": return "Nudity"
            case "graphic-media", "violence": return "Violent or graphic content"
            case "currents-ai-generated", "ai-generated": return "AI-generated content"
            case "nsfw": return "Adult content"
            default: return "Content label"
            }
        }
    }

    var body: some View {
        List {
            ForEach(notices) { item in
                Section {
                    Text(item.title).fontWeight(.medium)
                    if let key = item.subjectUri.split(separator: "/").last { Text("Save \(String(key))").font(.caption) }
                    if let raw = item.previewUrl, let url = URL(string: raw), url.scheme == "https" {
                        if revealed.contains(item.id) {
                            AsyncImage(url: url) { image in image.resizable().scaledToFit() }
                                placeholder: { ProgressView() }.frame(maxHeight: 240)
                                .accessibilityLabel("Image under review")
                        } else {
                            Button("Show image") { revealed.insert(item.id) }
                        }
                    }
                    if item.source == "label_applied" {
                        if item.disputed == true { Text("Your dispute is awaiting review.") }
                        else { Button("Dispute") { Task { await respond(item, "dispute") } } }
                        Button("Acknowledge") { Task { await respond(item, "ignore") } }
                    } else {
                        Button("Confirm") { Task { await respond(item, "confirm") } }
                        Button("Ignore") { Task { await respond(item, "ignore") } }
                    }
                } header: { Text(item.source == "label_applied" ? "Label applied" : "Suggested label") }
            }
            if busy { ProgressView("Loading moderation notices") }
            else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else if notices.isEmpty { Text("No pending content labels.") }
        }.disabled(busy).task { await load() }
    }

    private func load() async {
        busy = true
        defer { busy = false }
        do {
            let data = try await session.api.request("/api/me/attestations")
            notices = try JSONDecoder().decode(Page.self, from: data).items ?? []
            problem = nil
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }

    private func respond(_ item: Notice, _ action: String) async {
        guard !busy else { return }
        busy = true
        do {
            _ = try await session.api.request("/api/me/attestations/\(item.id)/\(action)", method: "POST")
            await load()
        } catch { busy = false; problem = session.message(for: error) }
    }
}
