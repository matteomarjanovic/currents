import SwiftUI

struct SettingsView: View {
    var body: some View {
        List {
            NavigationLink { PreferenceSettings(section: SettingsSection.account) } label: {
                Label("Account", systemImage: "person.crop.circle")
            }
            NavigationLink { PreferenceSettings(section: SettingsSection.feed) } label: {
                Label("Feed", systemImage: "list.bullet")
            }
            NavigationLink { SubscriptionSettings() } label: {
                Label("Subscription", systemImage: "creditcard")
            }
            NavigationLink { PreferencesView() } label: {
                Label("Moderation", systemImage: "shield")
            }
        }
        .navigationTitle("Settings")
    }
}

private enum SettingsSection: String {
    case account = "Account", feed = "Feed"
}

private struct AccountPreferences: Decodable {
    let gifAutoplay: Bool?
    let lastSaveRemovalAction: String?
    let saveSuggestionMode: String?
}

private struct AccountPreferencePatch: Encodable { let gifAutoplay: Bool; let lastSaveRemovalAction: String }

private struct FeedSettings: Encodable {
    let defaultFeed: String
    let excludedCollections: [String]
}

private struct IndexedFeedSettings: Decodable {
    let defaultFeed: String?
    let excludedCollections: [String]?
}

struct SupporterStatus: Decodable {
    let subscribed: Bool
    let active: Bool?
    let colorTrialsLeft: Int?

    var allowsSupporterFeatures: Bool { active ?? subscribed }
}

private struct PreferenceSettings: View {
    let section: SettingsSection
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var loading = true
    @State private var saving = false
    @State private var loaded = false
    @State private var problem: String?
    @State private var gifAutoplay = true
    @State private var removal = "ask"
    @State private var suggestion = "recommended-then-last-used"
    @State private var defaultFeed = "personal"
    @State private var excluded: Set<String> = []
    @State private var collections: [CollectionItem] = []
    @State private var deleting = false

    var body: some View {
        Form {
            if loading {
                ProgressView("Loading settings")
            } else if loaded {
                switch section {
                case .account: accountFields
                case .feed: feedFields
                }
            } else {
                Button("Try again") { Task { await load() } }
            }
            if let problem { Text(problem) }
        }
        .disabled(saving)
        .navigationTitle(section.rawValue).inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Save") { Task { await save() } }
                    .sheetConfirmationStyle().disabled(!loaded || saving)
            }
        }
        .task { if !loaded { await load() } }
        .sheet(isPresented: $deleting) {
            NavigationStack { DeleteAccountSettings() }
        }
    }

    @ViewBuilder private var accountFields: some View {
        if let viewer = session.viewer {
            Section {
                HStack(spacing: 12) {
                    ActorAvatar(actor: viewer, size: 44)
                    VStack(alignment: .leading) {
                        Text(viewer.displayName ?? viewer.handle).font(.headline)
                        Text("@\(viewer.handle)").foregroundStyle(.secondary)
                    }
                }
            }
        }
        Section {
            Toggle("Autoplay GIFs", isOn: $gifAutoplay)
        } footer: {
            Text("Controls animated GIF playback on the web.")
        }
        Section {
            Picker("Last collection save", selection: $removal) {
                Text("Ask every time").tag("ask")
                Text("Move to Profile").tag("move-to-profile")
                Text("Delete permanently").tag("delete")
            }
        } footer: {
            Text("Applies when an image has no other saves in your library.")
        }
        Section {
            Button("Sign out", role: .destructive) {
                Task {
                    do { try await session.signOut() }
                    catch { problem = session.message(for: error) }
                }
            }
            Button("Delete account", role: .destructive) { deleting = true }
        }
    }

    @ViewBuilder private var feedFields: some View {
        Section {
            Picker("Default feed", selection: $defaultFeed) {
                Text("General").tag("general")
                Text("Personal").tag("personal")
            }
            Picker("Quick Save destination", selection: $suggestion) {
                Text("Match, then follow my choice").tag("recommended-then-last-used")
                Text("Match every image").tag("recommended")
                Text("Always use my last choice").tag("last-used")
            }
        }
        Section {
            NavigationLink {
                ExcludedCollectionSettings(collections: collections, excluded: $excluded)
            } label: {
                LabeledContent("Excluded collections", value: String(excluded.count))
            }
        } footer: {
            Text("Images from these collections can still appear in Explore. The collections won’t influence personalization.")
        }
    }

    private func load() async {
        loading = true
        problem = nil
        defer { loading = false }
        do {
            let data = try await session.api.request("/api/preferences", reload: true)
            let prefs = try JSONDecoder().decode(AccountPreferences.self, from: data)
            gifAutoplay = prefs.gifAutoplay ?? true
            removal = prefs.lastSaveRemovalAction ?? "ask"
            suggestion = prefs.saveSuggestionMode ?? "recommended-then-last-used"
            if section == .feed, let viewer = session.viewer {
                let feed = try await session.api.request("/api/feed/preferences", reload: true)
                let prefs = try JSONDecoder().decode(IndexedFeedSettings.self, from: feed)
                excluded = Set(prefs.excludedCollections ?? [])
                defaultFeed = prefs.defaultFeed == "general" ? "general" : "personal"
                let indexed = try await session.api.collections(viewer.did)
                try Task.checkCancellation()
                collections = nav.mergeNewCollections(with: indexed).sorted { $0.name.lowercased() < $1.name.lowercased() }
            }
            loaded = true
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }

    private func save() async {
        guard loaded, !saving else { return }
        saving = true
        problem = nil
        defer { saving = false }
        do {
            switch section {
            case .account:
                let body = try JSONEncoder().encode(AccountPreferencePatch(gifAutoplay: gifAutoplay, lastSaveRemovalAction: removal))
                _ = try await session.api.request("/api/preferences", method: "PUT", body: body, type: "application/json")
            case .feed:
                let feed = try JSONEncoder().encode(FeedSettings(defaultFeed: defaultFeed, excludedCollections: excluded.sorted()))
                _ = try await session.api.request("/api/feed/preferences", method: "PUT", body: feed, type: "application/json")
                nav.level = defaultFeed == "general" ? .general : .personal
                let prefs = try JSONEncoder().encode(["saveSuggestionMode": suggestion])
                _ = try await session.api.request("/api/preferences", method: "PUT", body: prefs, type: "application/json")
            }
            problem = "Settings saved."
        } catch { problem = session.message(for: error) }
    }
}

private struct ExcludedCollectionSettings: View {
    let collections: [CollectionItem]
    @Binding var excluded: Set<String>
    @State private var search = ""

    var body: some View {
        List {
            ForEach(collections.filter { search.isEmpty || $0.name.lowercased().contains(search.lowercased()) }) { item in
                Toggle(destinationName(item, among: collections), isOn: Binding(get: {
                    excluded.contains(item.uri)
                }, set: { selected in
                    if selected { excluded.insert(item.uri) } else { excluded.remove(item.uri) }
                }))
            }
        }
        .searchable(text: $search, prompt: "Search collections")
        .navigationTitle("Excluded collections").inlineTitle()
    }
}

private struct SubscriptionSettings: View {
    @Environment(Session.self) private var session
    @State private var subscribed: Bool?
    @State private var problem: String?

    var body: some View {
        List {
            if let subscribed {
                Section("Currents Supporter") {
                    Text(subscribed ? "Subscribed" : "No active subscription")
                }
            } else if let problem {
                Text(problem)
                Button("Try again") { Task { await load() } }
            } else {
                ProgressView("Loading subscription")
            }
        }
        .navigationTitle("Subscription").inlineTitle()
        .task { await load() }
    }

    private func load() async {
        problem = nil
        do {
            let data = try await session.api.request("/api/supporter/status", reload: true)
            subscribed = try JSONDecoder().decode(SupporterStatus.self, from: data).subscribed
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }
}

private struct DeleteAccountSettings: View {
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var deleteRecords = false
    @State private var confirming = false
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        Form {
            Text("This removes your profile, collections, and saves from Currents and stops indexing your data.")
            Section {
                Toggle("Also delete Currents records from my AT Protocol repository", isOn: $deleteRecords)
            } footer: {
                Text(deleteRecords ? "Record deletion is permanent and runs in the background." :
                    "Your records stay in your AT Protocol repository and can be restored by signing in again.")
            }
            if let problem { Text(problem) }
            Button("Delete account", role: .destructive) { confirming = true }
        }
        .disabled(busy)
        .interactiveDismissDisabled(busy)
        .navigationTitle("Delete account").inlineTitle()
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) } }
        .alert("Delete your account?", isPresented: $confirming) {
            Button("Delete account", role: .destructive) { Task { await deleteAccount() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(deleteRecords ? "Your Currents records will also be permanently deleted from your AT Protocol repository." :
                "Your Currents records stay in your AT Protocol repository.")
        }
    }

    private func deleteAccount() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            let body = try JSONEncoder().encode(["deletePdsData": deleteRecords])
            _ = try await session.api.request("/api/account/delete", method: "POST", body: body, type: "application/json")
            try session.forget()
        } catch { problem = session.message(for: error) }
    }
}
