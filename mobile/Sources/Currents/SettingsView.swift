import SwiftUI

struct SettingsView: View {
    var body: some View {
        List {
            Section {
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
            Section("Help and legal") {
                Link(destination: CurrentsAPI.address("/privacy")) {
                    Label("Privacy Policy", systemImage: "hand.raised")
                }
                Link(destination: CurrentsAPI.address("/terms")) {
                    Label("Terms of Service", systemImage: "doc.text")
                }
                Link(destination: URL(string: "mailto:support@currents.is")!) {
                    Label {
                        VStack(alignment: .leading) {
                            Text("Contact Support")
                            Text("support@currents.is").font(.footnote).foregroundStyle(.secondary)
                                #if !SKIP
                                .textSelection(.enabled)
                                #endif
                        }
                    } icon: { Image(systemName: "envelope") }
                }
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
    let apple: Bool?
    let polar: Bool?
    let storeKit: Bool?
    var hasPolar: Bool { polar ?? (subscribed && apple != true) }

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
    @State private var confirmingSignOut = false
    @State private var confirmingDeactivation = false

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
        .alert("Deactivate your account?", isPresented: $confirmingDeactivation) {
            Button("Deactivate account", role: .destructive) { Task { await deactivate() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("You’ll be signed out. Your profile, collections and saves will be hidden on Currents until you sign in again. Public records may still appear on other services. Any subscription stays active.")
        }
    }

    private func deactivate() async {
        guard !saving else { return }
        saving = true
        defer { saving = false }
        do {
            _ = try await session.api.request("/api/account/deactivate", method: "POST")
            try session.forget()
        } catch { problem = session.message(for: error) }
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
            Button("Sign out", role: .destructive) { confirmingSignOut = true }
                .confirmationDialog("Sign out of Currents?", isPresented: $confirmingSignOut, titleVisibility: .visible) {
                    Button("Sign out", role: .destructive) {
                        Task {
                            do { try await session.signOut() }
                            catch { problem = session.message(for: error) }
                        }
                    }
                    Button("Cancel", role: .cancel) {}
                }
        }
        Section {
            Button("Deactivate account", role: .destructive) { confirmingDeactivation = true }
            Button("Delete account", role: .destructive) { deleting = true }
        }.tint(.red).foregroundStyle(.red)
    }

    @ViewBuilder private var feedFields: some View {
        Section {
            Picker("Default feed", selection: $defaultFeed) {
                Text(FeedLevel.personal.rawValue).tag("personal")
                Text(FeedLevel.general.rawValue).tag("general")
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
                Toggle(isOn: Binding(get: {
                    excluded.contains(item.uri)
                }, set: { selected in
                    if selected { excluded.insert(item.uri) } else { excluded.remove(item.uri) }
                })) {
                    collectionMatch(destinationName(item, among: collections), search)
                }
            }
        }
        .searchable(text: $search, prompt: "Search collections")
        .navigationTitle("Excluded collections").inlineTitle()
    }
}

#if os(iOS) && !SKIP
typealias SubscriptionSettings = AppleSubscriptionView
#else
struct SubscriptionSettings: View {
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

#endif

private struct DeleteAccountSettings: View {
    @Environment(Session.self) private var session
    @Environment(\.dismiss) private var dismiss
    @State private var confirming = false
    @State private var busy = false
    @State private var problem: String?
    @State private var subscribed: Bool?
    @State private var apple = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let viewer = session.viewer {
                    HStack(spacing: 12) {
                        ActorAvatar(actor: viewer, size: 44)
                        Text("@\(viewer.handle)").font(.headline)
                    }
                    #if !SKIP
                    .accessibilityElement(children: .combine)
                    #endif
                }
                Text("Deleting your account **permanently removes** your Currents profile, saves, collections, follows, favourites, blocks and preferences.")
                if apple {
                    Text("**Apple billing continues after account deletion.** Cancel your subscription through Apple before deleting your account to avoid future charges.")
                    Link("Manage Apple subscription", destination: URL(string: "https://apps.apple.com/account/subscriptions")!)
                }
                if subscribed == true {
                    Text("**Your Supporter subscription will end immediately.** You’ll lose any remaining paid time and won’t be charged for renewal.")
                }
                Text("Your profile disappears first. Removing your Currents records from your account provider can take minutes to days, depending on your library size.")
                Text("Your AT Protocol account and other apps like Bluesky are unaffected. Other people’s copies may remain.")
                Text("Open reports about your account have a 30-day review window. We keep image safety decisions and signed labels, which can include your account ID.")
                if let problem { Text(problem).foregroundStyle(.red) }
                if subscribed == nil && problem == nil {
                    ProgressView("Checking subscription")
                } else if subscribed == nil {
                    Button("Try again") { Task { await loadSubscription() } }
                } else {
                    Button(role: .destructive) { confirming = true } label: {
                        Group {
                            if busy { ProgressView() } else { Text("Delete account").fontWeight(.semibold) }
                        }
                        .foregroundStyle(Color.black)
                        .frame(maxWidth: .infinity, minHeight: 32)
                    }
                    .buttonStyle(.borderedProminent)
                    #if !SKIP
                    .buttonBorderShape(.capsule)
                    .controlSize(.large)
                    #endif
                    .tint(Color.red)
                    .padding(.top, 8)
                }
            }
            .padding(24)
        }
        .disabled(busy)
        .task { await loadSubscription() }
        .interactiveDismissDisabled(busy)
        .navigationTitle("Delete account").inlineTitle()
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) } }
        .alert("Delete your Currents account?", isPresented: $confirming) {
            Button("Delete account", role: .destructive) { Task { await submit() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This cannot be undone. Signing in again won’t cancel deletion.")
        }
    }

    private func loadSubscription() async {
        problem = nil
        do {
            let status = try await session.api.supporterStatus()
            subscribed = status.hasPolar
            apple = status.apple == true
        } catch { problem = session.message(for: error) }
    }

    private func submit() async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            let body = try JSONEncoder().encode(["deletePdsData": true, "cancelSupporter": subscribed == true])
            let data = try await session.api.request("/api/account/delete", method: "POST", body: body, type: "application/json")
            let receipt = try JSONDecoder().decode(DeletionReceipt.self, from: data)
            #if os(iOS) && !SKIP
            if let did = session.viewer?.did {
                for key in ["lastCollection.", "exploreFeedCollection.", "organizeGridStyle."] {
                    UserDefaults.standard.removeObject(forKey: key + did)
                }
            }
            #endif
            try session.setDeletionReceipt(receipt.receipt)
            try session.forget()
        } catch APIError.subscriptionChanged {
            subscribed = true
            problem = session.message(for: APIError.subscriptionChanged)
        } catch { problem = session.message(for: error) }
    }
}

private struct DeletionReceipt: Codable { let receipt: String }

struct DeletionStatusView: View {
    let receipt: String
    @Environment(Session.self) private var session
    @State private var status = "pending"
    @State private var signingIn = false
    @State private var problem: String?

    var body: some View {
        VStack(spacing: 16) {
            if status == "complete" {
                Image(systemName: "checkmark.circle").font(.largeTitle).foregroundStyle(.green)
                Text("Account deleted").font(.title2.bold())
                Text("Your Currents data has been deleted from the app and from your account provider.")
            } else if status == "expired" {
                Text("Deletion status unavailable").font(.title2.bold())
                Text("This device can no longer check the request. This does not cancel deletion.")
            } else if status == "authorization" {
                Text("Sign in to finish deletion").font(.title2.bold())
                Text("Currents needs permission to finish removing your records. Sign in with the same account, then close the sign-in window.")
            } else {
                ProgressView()
                Text("Deleting your account").font(.title2.bold())
                Text("Your profile has been removed. Deletion continues in the background. Reopen Currents to check progress.")
            }
            if let problem { Text(problem) }
            let finished = status == "complete" || status == "expired"
            Button(finished ? "Done" : "Go to sign in") {
                if finished {
                    do { try session.setDeletionReceipt(nil) }
                    catch { problem = session.message(for: error) }
                } else {
                    signingIn = true
                }
            }.buttonStyle(.borderedProminent)
        }
        .multilineTextAlignment(.center).padding(28)
        .sheet(isPresented: $signingIn) { SignInView() }
        .task {
            while !Task.isCancelled {
                do {
                    let body = try JSONEncoder().encode(DeletionReceipt(receipt: receipt))
                    let data = try await CurrentsAPI(token: nil).request("/api/account/deletion-status", method: "POST", body: body, type: "application/json")
                    status = try JSONDecoder().decode([String: String].self, from: data)["status"] ?? "pending"
                    problem = nil
                    if status == "complete" { return }
                } catch APIError.expiredDeletionReceipt {
                    status = "expired"
                    problem = nil
                    return
                } catch {
                    problem = "Can’t check progress right now. We’ll retry automatically."
                }
                try? await Task.sleep(nanoseconds: 15_000_000_000)
            }
        }
    }
}
