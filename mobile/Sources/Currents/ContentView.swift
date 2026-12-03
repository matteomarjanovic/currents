import SwiftUI
import SkipAuthenticationServices

struct SignInView: View {
    @Environment(Session.self) private var session
    @Environment(\.webAuthenticationSession) private var browser: WebAuthenticationSession
    @State private var handle = ""
    @State private var working = false
    @State private var error: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Image("Wordmark", bundle: .module).renderingMode(.template).resizable()
                    .scaledToFit().frame(height: 24).frame(maxWidth: .infinity).padding(.vertical, 24)
                Button { Task { await signIn("https://bsky.social") } } label: {
                    SolidPill(title: "Login with Bluesky").frame(maxWidth: .infinity)
                }
                Button("Login with Blacksky") { Task { await signIn("https://blacksky.app") } }
                    .frame(maxWidth: .infinity, minHeight: 48)
                Text("Or use your custom PDS").font(.footnote).foregroundStyle(CurrentsStyle.subtle)
                Text("Your handle").fontWeight(.medium)
                TextField("handle.bsky.social", text: $handle).textFieldStyle(.roundedBorder)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
                Button { Task { await signIn(handle) } } label: {
                    SolidPill(title: working ? "Logging in…" : "Log in").frame(maxWidth: .infinity)
                }.disabled(handle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                if let error { Text(error) }
                Link("Don’t have an Atmosphere account? Sign up", destination: CurrentsAPI.address("/register"))
                    .font(.footnote)
            }.padding(24).disabled(working)
        }
    }

    private func signIn(_ identifier: String) async {
        working = true
        error = nil
        defer { working = false }
        #if SKIP
        let scheme = "is.currents.app"
        #else
        let scheme = "currents"
        #endif
        let start = CurrentsAPI.address("/oauth/login", [
            URLQueryItem(name: "username", value: identifier.trimmingCharacters(in: .whitespacesAndNewlines)),
            URLQueryItem(name: "return_to", value: scheme + "://oauth-callback")
        ])
        do {
            let callback = try await browser.authenticate(using: start, callback: .customScheme(scheme),
                                                           preferredBrowserSession: .shared, additionalHeaderFields: [:])
            let token = try CurrentsAPI.callbackToken(callback, scheme: scheme)
            try await session.open(token, persist: true)
        } catch {
            if let failure = error as? ASWebAuthenticationSessionError, failure.code == .canceledLogin { return }
            self.error = "Sign-in did not finish. Check your handle and try again."
        }
    }
}

struct AccountView: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(Session.self) private var session
    @State private var problem: String?

    @AppStorage("appearance") private var appearance = "System"

    var body: some View {
        List {
            Picker("Appearance", selection: $appearance) {
                ForEach(["System", "Light", "Dark"], id: \.self) { value in Text(value).tag(value) }
            }
            if let viewer = session.viewer {
                Section("Signed in as") {
                    Text(viewer.displayName ?? viewer.handle).font(.headline)
                    Text("@\(viewer.handle)").foregroundStyle(.secondary)
                }
                NavigationLink("Content preferences") { PreferencesView() }
                Button("Sign out", role: .destructive) {
                    Task {
                        do { try await session.signOut() }
                        catch { problem = "Could not clear your session. Try again." }
                    }
                }
                if let problem { Text(problem) }
            }
        }.navigationTitle("Settings")
        .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } } }
    }
}

struct PreferencesView: View {
    @Environment(Session.self) private var session
    @State private var pending = false
    @State private var error: String?
    @State private var draft = Moderation.guest
    var body: some View {
        Form {
            axis("Explicit images", value: $draft.porn)
            axis("Sexual content", value: $draft.sexual)
            axis("Nudity", value: $draft.nudity)
            axis("Graphic media", value: $draft.graphicMedia)
            axis("AI-generated", value: $draft.aiGenerated, allowBlur: false)
            if let error { Text(error) }
        }.disabled(pending).onAppear { draft = session.prefs }
            .navigationTitle("Content preferences").inlineTitle()
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button(pending ? "Saving…" : "Save") { Task { await savePreferences() } }
                        .sheetConfirmationStyle().disabled(pending)
                }
            }
    }

    private func savePreferences() async {
        guard !pending else { return }
        pending = true
        error = nil
        defer { pending = false }
        do {
            let body = try JSONEncoder().encode(draft)
            _ = try await session.api.request("/api/moderation/prefs", method: "PUT", body: body, type: "application/json")
            session.prefs = draft
            error = "Preferences saved."
        } catch { self.error = session.message(for: error) }
    }

    private func axis(_ name: String, value: Binding<String>, allowBlur: Bool = true) -> some View {
        Picker(name, selection: value) {
            Text("Show").tag("show")
            if allowBlur { Text("Blur").tag("blur") }
            Text("Hide").tag("hide")
        }
    }
}
