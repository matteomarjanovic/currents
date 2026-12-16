import SwiftUI
import SkipAuthenticationServices

struct BlockedAccount: Decodable, Identifiable {
    let uri: String
    let did: String
    let handle: String
    let displayName: String?
    let avatar: String?
    var id: String { uri }
}

private struct BlockList: Decodable { let blocks: [BlockedAccount] }

private struct AccountReport: Encodable {
    let subject: [String: String]
    let reason: String
    let reasonType: String
}

extension CurrentsAPI {
    func block(_ did: String) async throws {
        let data = try JSONEncoder().encode(["subject": did])
        _ = try await request("/api/block", method: "POST", body: data, type: "application/json")
    }

    func unblock(_ uri: String, viewer: String) async throws {
        guard let key = socialRecordKey(uri, viewerDID: viewer, collection: "block") else {
            throw AppProblem(message: "Could not identify this block.")
        }
        _ = try await request("/api/block/" + key, method: "DELETE")
    }

    func reportAccount(_ did: String, reason: String) async throws {
        let report = AccountReport(subject: ["$type": "com.atproto.admin.defs#repoRef", "did": did],
                            reason: reason, reasonType: "com.atproto.moderation.defs#reasonOther")
        _ = try await request("/xrpc/com.atproto.moderation.createReport", method: "POST",
                              body: JSONEncoder().encode(report), type: "application/json")
    }
}

struct AccountSafetyActions: View {
    let actor: Actor
    @Binding var action: String

    var body: some View {
        Button { action = "report" } label: { Label("Report user", systemImage: "flag") }
        Button(role: .destructive) { action = "block" } label: {
            Label("Block @"+actor.handle, systemImage: "hand.raised")
        }
    }
}

struct AccountSafetySheet: View {
    let actor: Actor
    let action: String
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @Environment(\.dismiss) private var dismiss
    @State private var selected: Set<String> = []
    @State private var details = ""
    @State private var reviewing = false
    @State private var busy = false
    @State private var problem: String?
    @Environment(\.webAuthenticationSession) private var browser: WebAuthenticationSession
    @State private var needsLogin = false

    private let reasons = [
        "Spam or scams", "Harassment or bullying", "Hate speech", "Impersonation",
        "Sexual content", "Violence or threats", "Child safety", "Privacy violation",
        "Copyright infringement", "Other"
    ]

    private var accountName: String {
        if let name = actor.displayName, !name.isEmpty { return name + " (@" + actor.handle + ")" }
        return "@" + actor.handle
    }

    private var bullets: String {
        reasons.filter { selected.contains($0) }.map { "• " + $0 }.joined(separator: "\n")
    }

    private var reportText: String {
        let trimmed = details.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? bullets : bullets + "\n\n" + trimmed
    }

    var body: some View {
        NavigationStack {
            Group {
                if action == "block" { blockConfirmation }
                else { reasonList }
            }
            .navigationTitle(action == "block" ? "Block user" : "Report user").inlineTitle()
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.disabled(busy) }
                if action == "report" {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Next") { reviewing = true }.sheetConfirmationStyle().disabled(selected.isEmpty)
                    }
                }
            }
            .navigationDestination(isPresented: $reviewing) { reportReview }
            .alert("Sign in again?", isPresented: $needsLogin) {
                Button("Cancel", role: .cancel) {}
                Button("Sign in again") { Task { await reauthorize() } }
            } message: {
                if let viewer = session.viewer {
                    Text("Sign in as @\(viewer.handle) to give Currents permission to block accounts. Then tap Block user again.")
                }
            }
        }
        .interactiveDismissDisabled(busy)
        #if os(iOS) && !SKIP
        .presentationDetents(action == "block" ? [.medium, .large] : [.large])
        .presentationBackground(action == "block" ? CurrentsStyle.surface : Color(uiColor: .systemGroupedBackground))
        #endif
    }

    private var blockConfirmation: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text("If you block \(accountName), neither of you will see the other’s content or be able to follow or interact with each other on Currents while signed in.")
                Text("They won’t get a notification. The block is a public record on the AT Protocol.")
                    .foregroundStyle(.primary)
                Button(role: .destructive) {
                    Task { await submit() }
                } label: {
                    Text("Block user").font(.headline).frame(maxWidth: .infinity, minHeight: 44)
                }
                .buttonStyle(.borderedProminent)
                .tint(.red)
                .padding(.top, 8)
                feedback
            }
            .padding(20)
        }
        .disabled(busy)
    }

    private var reasonList: some View {
        List {
            Section {
                ForEach(reasons, id: \.self) { reason in
                    Button {
                        if selected.contains(reason) { selected.remove(reason) }
                        else { selected.insert(reason) }
                    } label: {
                        HStack {
                            Text(reason)
                            Spacer()
                            Image(systemName: selected.contains(reason) ? "checkmark.circle.fill" : "circle")
                                .accessibilityHidden(true)
                        }
                        .frame(minHeight: 36)
                    }
                    .accessibilityAddTraits(selected.contains(reason) ? AccessibilityTraits.isSelected : [])
                }
            } header: {
                Text("Why are you reporting \(accountName)? Select all that apply.")
                    .font(.body).foregroundStyle(.primary).textCase(nil)
                    .padding(.bottom, 8)
            }
        }
    }

    private var reportReview: some View {
        Form {
            Section {
                VStack(alignment: .leading, spacing: 12) {
                    Text("You are reporting \(accountName) for:")
                    Text(bullets).lineSpacing(5)
                }
                .padding(.vertical, 6)
            }
            Section("Add more detail (optional)") {
                TextEditor(text: $details)
                    .frame(minHeight: 112)
                    .accessibilityLabel("Add more detail")
                if reportText.utf8.count > 4096 { Text("Please shorten your description.").foregroundStyle(.red) }
            }
            feedback
        }
        .disabled(busy)
        .navigationTitle("Review report").inlineTitle()
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Submit") { Task { await submit() } }
                    .sheetConfirmationStyle().disabled(busy || selected.isEmpty || reportText.utf8.count > 4096)
            }
        }
    }

    @ViewBuilder private var feedback: some View {
        if busy { ProgressView() }
        if let problem { Text(problem) }
    }

    private func reauthorize() async {
        guard let viewer = session.viewer, !busy else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            try await session.authenticate(viewer.handle, using: browser, expectedDID: viewer.did)
        } catch {
            if let failure = error as? ASWebAuthenticationSessionError, failure.code == .canceledLogin { return }
            problem = (error as? AppProblem)?.message ?? "Sign-in did not finish. Please try again."
        }
    }

    private func submit() async {
        guard let viewer = session.viewer, !busy else { return }
        problem = nil
        busy = true
        defer { busy = false }
        do {
            if action == "block" { try await session.api.block(actor.did) }
            else { try await session.api.reportAccount(actor.did, reason: reportText) }
            guard session.viewer?.did == viewer.did else { return }
            dismiss()
            if action == "block" { nav.blocksChanged() }
            nav.saveNotice = SaveNotice(message: action == "block" ? "User blocked" : "Report sent", success: true)
        } catch {
            if action == "block", case APIError.scopeMissing = error {
                needsLogin = true
            } else {
                problem = session.message(for: error)
            }
        }
    }
}

struct BlockedAccountsView: View {
    @Environment(Session.self) private var session
    @Environment(MobileNavigation.self) private var nav
    @State private var accounts: [BlockedAccount] = []
    @State private var loading = true
    @State private var problem: String?
    @State private var pending: BlockedAccount?
    @State private var busy = false
    @State private var needsLogin = false

    var body: some View {
        List {
            if loading { ProgressView("Loading blocked accounts") }
            if let problem {
                Text(problem)
                if needsLogin { NavigationLink("Sign in again") { SignInView() } }
                else { Button("Try again") { Task { await load() } } }
            } else if !loading && accounts.isEmpty {
                Text("No blocked accounts").foregroundStyle(.secondary)
            }
            ForEach(accounts) { account in
                HStack {
                    ActorDirectoryRow(actor: Actor(did: account.did, handle: account.handle, avatar: account.avatar,
                        displayName: account.displayName == "" ? nil : account.displayName))
                    Spacer()
                    Button("Unblock") { pending = account }.buttonStyle(.bordered)
                }
            }
        }
        .disabled(busy)
        .navigationTitle("Blocked accounts").inlineTitle()
        .task { await load() }
        .alert("Unblock user?", isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }),
               presenting: pending) { account in
            Button("Unblock") { Task { await unblock(account) } }
            Button("Cancel", role: .cancel) {}
        } message: { account in Text("Allow interactions with @"+account.handle+" again on Currents.") }
    }

    private func load() async {
        loading = true
        problem = nil
        defer { loading = false }
        do {
            let data = try await session.api.request("/xrpc/is.currents.graph.getBlocks", reload: true)
            accounts = try JSONDecoder().decode(BlockList.self, from: data).blocks
        } catch { if !Task.isCancelled { problem = session.message(for: error) } }
    }

    private func unblock(_ account: BlockedAccount) async {
        guard let viewer = session.viewer else { return }
        busy = true
        defer { busy = false }
        do {
            try await session.api.unblock(account.uri, viewer: viewer.did)
            guard session.viewer?.did == viewer.did else { return }
            accounts.removeAll { $0.uri == account.uri }
            nav.blocksChanged()
            nav.saveNotice = SaveNotice(message: "User unblocked", success: true)
        } catch {
            if case APIError.scopeMissing = error { needsLogin = true }
            problem = session.message(for: error)
        }
    }
}
