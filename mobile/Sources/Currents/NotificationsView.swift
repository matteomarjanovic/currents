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
    @Environment(MobileNavigation.self) private var nav
    @State private var items: [Actor] = []
    @State private var cursor: String?
    @State private var busy = true
    @State private var problem: String?
    @State private var followProblem: String?
    @State private var needsSignIn = false
    private struct Page: Decodable {
        let items: [Actor]?
        let cursor: String?
        let unseenCount: Int
    }

    var body: some View {
        List {
            if let followProblem {
                VStack(alignment: .leading, spacing: 8) {
                    Text(followProblem)
                    if needsSignIn { NavigationLink("Sign in again") { SignInView() } }
                }
            }
            ForEach(items, id: \.did) { actor in
                HStack(spacing: 10) {
                    Button { open(actor) } label: {
                        HStack(spacing: 10) {
                            ActorAvatar(actor: actor, size: 44)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(actor.displayName ?? actor.handle).fontWeight(.medium).lineLimit(2)
                                Text("@\(actor.handle) followed you")
                                    .font(.subheadline).foregroundStyle(CurrentsStyle.subtle)
                            }
                        }.frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
                        #if !SKIP
                        .contentShape(Rectangle())
                        #endif
                    }.buttonStyle(.plain)
                    if let viewer = session.viewer, viewer.did != actor.did {
                        followButton(actor, viewerDID: viewer.did)
                    }
                }
            }
            if busy {
                if !items.isEmpty { ProgressView("Loading activity") }
            } else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else if cursor != nil { Button("Load more") { Task { await load() } } }
            else if items.isEmpty { Text("When someone follows you, they’ll appear here.") }
        }
        .overlay {
            if busy && items.isEmpty { CenteredProgress(title: "Loading activity") }
        }
        .task { await load() }
    }

    private func followButton(_ actor: Actor, viewerDID: String) -> some View {
        let record = nav.activityFollowEdits[actor.did] ?? actor.followUri ?? ""
        let following = nav.activityFollowEdits[actor.did] == nil
            ? actor.youFollow == true || !record.isEmpty : !record.isEmpty
        let working = nav.changingActivityFollows.contains(actor.did)
        return Button {
            Task { await toggleFollow(actor, viewerDID: viewerDID, existing: record) }
        } label: {
            Text(following ? "Following" : "Follow back")
                .font(.footnote.weight(.semibold))
                .padding(.horizontal, 12).frame(minHeight: 44)
                .foregroundStyle(following ? CurrentsStyle.ink : CurrentsStyle.surface)
                .background(following ? CurrentsStyle.muted : CurrentsStyle.fill)
                .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .fixedSize(horizontal: true, vertical: false)
        .disabled(working || (following && record.isEmpty))
        .accessibilityLabel(following ? "Following \(actor.displayName ?? actor.handle)" : "Follow back \(actor.displayName ?? actor.handle)")
    }

    private func toggleFollow(_ actor: Actor, viewerDID: String, existing: String) async {
        guard session.viewer?.did == viewerDID, !nav.changingActivityFollows.contains(actor.did) else { return }
        followProblem = nil
        needsSignIn = false
        do {
            try await nav.toggleFollow(actor.did, existing: existing, session: session)
        } catch {
            guard session.viewer?.did == viewerDID else { return }
            if case APIError.scopeMissing = error { needsSignIn = true }
            followProblem = session.message(for: error)
        }
    }

    private func load() async {
        busy = true
        defer { busy = false }
        do {
            var query = [URLQueryItem(name: "limit", value: "30")]
            if let cursor { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let data = try await session.api.request("/api/me/social", query: query, reload: cursor == nil)
            let page = try JSONDecoder().decode(Page.self, from: data)
            try Task.checkCancellation()
            let first = cursor == nil
            let seen = Set(items.map { $0.did })
            let incoming = page.items ?? []
            for actor in incoming {
                if let edited = nav.activityFollowEdits[actor.did], edited == (actor.followUri ?? ""),
                   !nav.changingActivityFollows.contains(actor.did) {
                    nav.activityFollowEdits.removeValue(forKey: actor.did)
                }
            }
            items.append(contentsOf: incoming.filter { !seen.contains($0.did) })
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
                    if session.prefs.visibility(labels: [item.labelVal ?? ""] + Moderation.provisionalLabels([item.category ?? "unknown"])) == "show",
                       let raw = item.previewUrl, let url = URL(string: raw), url.scheme == "https" {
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
            if busy {
                if !notices.isEmpty { ProgressView("Loading moderation notices") }
            } else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else if notices.isEmpty { Text("No pending content labels.") }
        }
        .overlay {
            if busy && notices.isEmpty { CenteredProgress(title: "Loading moderation notices") }
        }
        .disabled(busy).task { await load() }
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
