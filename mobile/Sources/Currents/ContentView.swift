import SwiftUI
import SkipAuthenticationServices

extension Session {
    func authenticate(_ input: String, using browser: WebAuthenticationSession, expectedDID: String? = nil) async throws {
        #if SKIP
        let scheme = "is.currents.app"
        #else
        let scheme = "currents"
        #endif
        let start = CurrentsAPI.address("/oauth/login", [
            URLQueryItem(name: "username", value: input),
            URLQueryItem(name: "return_to", value: scheme + "://oauth-callback")
        ])
        let callback = try await browser.authenticate(using: start, callback: .customScheme(scheme),
                                                           preferredBrowserSession: .shared, additionalHeaderFields: [:])
        let token = try CurrentsAPI.callbackToken(callback, scheme: scheme)
        try await open(token, persist: true, expectedDID: expectedDID)
    }
}

struct SignInView: View {
    var onSignedIn: (() -> Void)? = nil
    @Environment(Session.self) private var session
    @Environment(\.webAuthenticationSession) private var browser: WebAuthenticationSession
    @State private var handle = ""
    @State private var activeLogin: String?
    @State private var error: String?

    private var working: Bool { activeLogin != nil }
    private var trimmedHandle: String { handle.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        GeometryReader { geometry in
            ScrollView {
                VStack(spacing: 20) {
                    Image("Wordmark", bundle: .module).renderingMode(.template).resizable()
                        .scaledToFit().frame(height: 26).foregroundStyle(CurrentsStyle.ink)
                        .accessibilityHidden(true)
                    signInCard
                    footer
                }
                .frame(maxWidth: 400)
                .padding(.horizontal, 20)
                .padding(.vertical, 24)
                .frame(maxWidth: .infinity, minHeight: geometry.size.height)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .background(CurrentsStyle.wash.ignoresSafeArea())
        .foregroundStyle(CurrentsStyle.ink)
    }

    private var signInCard: some View {
        let shape = RoundedRectangle(cornerRadius: 24)
        return VStack(spacing: 20) {
            VStack(spacing: 5) {
                Text("Welcome back")
                    .font(CurrentsStyle.font(28, relativeTo: .title)).fontWeight(.semibold)
                    .accessibilityAddTraits(.isHeader)
                Text("Log in with your Atmosphere account")
                    .font(.subheadline).foregroundStyle(CurrentsStyle.subtle)
            }
            .frame(maxWidth: .infinity)
            .multilineTextAlignment(.center)

            VStack(spacing: 8) {
                provider("Log in with Bluesky", mark: "Bluesky", host: "https://bsky.social")
                provider("Log in with Eurosky", mark: "Eurosky", host: "https://eurosky.social")
                provider("Log in with Blacksky", mark: "Blacksky", host: "https://blacksky.app")
            }

            handleForm

            if let error {
                Text(error).font(.footnote).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(20)
        .background(CurrentsStyle.surface, in: shape)
        .overlay { shape.strokeBorder(CurrentsStyle.ink.opacity(0.10)).allowsHitTesting(false) }
        .disabled(working)
    }

    private func provider(_ title: LocalizedStringKey, mark: String, host: String) -> some View {
        let shape = Capsule()
        return Button {
            Task { await signIn(host) }
        } label: {
            HStack(spacing: 12) {
                // Provider artwork comes from the web sign-in, which credits Font Awesome for Bluesky.
                Image(mark, bundle: .module).renderingMode(.template).resizable().scaledToFit()
                    .frame(width: 19, height: 19).accessibilityHidden(true)
                Text(title).font(.body.weight(.medium))
                Spacer(minLength: 4)
                if activeLogin == host {
                    ProgressView().accessibilityLabel("Signing in")
                } else {
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold))
                        .foregroundStyle(.secondary).accessibilityHidden(true)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 8)
            .frame(minHeight: 48)
            .background(CurrentsStyle.paper, in: shape)
            .overlay { shape.strokeBorder(CurrentsStyle.ink.opacity(0.12)).allowsHitTesting(false) }
        }
        .buttonStyle(.plain)
    }

    private var handleForm: some View {
        let shape = Capsule()
        let separator = Text("Or use your handle")
        return VStack(spacing: 10) {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    Rectangle().fill(CurrentsStyle.ink.opacity(0.12)).frame(height: 1).accessibilityHidden(true)
                    separator.fixedSize()
                    Rectangle().fill(CurrentsStyle.ink.opacity(0.12)).frame(height: 1).accessibilityHidden(true)
                }
                separator.multilineTextAlignment(.center)
            }
            .font(.footnote)
            .foregroundStyle(CurrentsStyle.subtle)

            TextField("Handle or PDS URL", text: $handle,
                      prompt: Text("Handle or PDS URL").foregroundStyle(CurrentsStyle.subtle))
                .textFieldStyle(.plain)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .onSubmit { Task { await signIn(handle) } }
                .padding(.horizontal, 14)
                .frame(minHeight: 48)
                .background(CurrentsStyle.paper, in: shape)
                .overlay { shape.strokeBorder(CurrentsStyle.ink.opacity(0.12)).allowsHitTesting(false) }

            Button { Task { await signIn(handle) } } label: {
                Text(activeLogin == trimmedHandle && working ? "Logging in…" : "Log in")
                    .font(.body.weight(.semibold))
                    .frame(maxWidth: .infinity, minHeight: 48)
                    .padding(.horizontal, 12)
                    .foregroundStyle(trimmedHandle.isEmpty ? CurrentsStyle.ink : CurrentsStyle.surface)
                    .background(trimmedHandle.isEmpty ? CurrentsStyle.muted : CurrentsStyle.fill, in: shape)
            }
            .buttonStyle(.plain)
            .disabled(trimmedHandle.isEmpty)
        }
    }

    private var footer: some View {
        VStack(spacing: 0) {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 6) {
                    Text("New to the Atmosphere?").foregroundStyle(CurrentsStyle.subtle)
                    signUp
                }.fixedSize()
                VStack(spacing: 0) {
                    Text("New to the Atmosphere?").foregroundStyle(CurrentsStyle.subtle).multilineTextAlignment(.center)
                    signUp
                }
            }
            HStack(spacing: 16) {
                Link("Terms of Service", destination: CurrentsAPI.address("/terms")).frame(minHeight: 44)
                Link("Privacy Policy", destination: CurrentsAPI.address("/privacy")).frame(minHeight: 44)
            }
            .multilineTextAlignment(.center)
            .font(.footnote)
        }
        .tint(CurrentsStyle.ink)
    }

    private var signUp: some View {
        Link("Sign up", destination: CurrentsAPI.address("/register"))
            .fontWeight(.semibold).frame(minHeight: 44)
    }

    private func signIn(_ identifier: String) async {
        let input = identifier.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !working, !input.isEmpty else { return }
        activeLogin = input
        error = nil
        defer { activeLogin = nil }
        do {
            try await session.authenticate(input, using: browser)
            onSignedIn?()
        } catch {
            if let failure = error as? ASWebAuthenticationSessionError, failure.code == .canceledLogin { return }
            self.error = "Sign-in did not finish. Check your handle and try again."
        }
    }
}

struct PreferencesView: View {
    @Environment(Session.self) private var session
    @State private var pending = false
    @State private var error: String?
    @State private var draft = Moderation.guest
    var body: some View {
        Form {
            Section {
                NavigationLink { BlockedAccountsView() } label: {
                    Label("Blocked accounts", systemImage: "hand.raised")
                }
            }
            Section("Content visibility") {
                axis("Porn", value: $draft.porn)
                axis("Sexual content", value: $draft.sexual)
                axis("Nudity", value: $draft.nudity)
                axis("Graphic violence", value: $draft.graphicMedia)
                axis("AI-generated", value: $draft.aiGenerated, allowBlur: false)
            }
            if let error { Text(error) }
        }.disabled(pending).onAppear { draft = session.prefs }
            .navigationTitle("Moderation").inlineTitle()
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
