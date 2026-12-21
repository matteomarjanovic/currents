import Foundation
import Observation
import SkipKeychain

@MainActor @Observable final class Session {
    static let key = CurrentsAPI.sessionKey
    private var token: String?
    var viewer: Actor?
    var prefs = Moderation.guest
    var deletionReceipt: String?
    var billingRevision = 0
    var ready = false
    var problem: String?
    var api: CurrentsAPI { CurrentsAPI(token: token) }

    func restore() async {
        #if os(iOS) && DEBUG && targetEnvironment(simulator)
        if LibraryTestFixture.enabled {
            if LibraryTestFixture.slowStart {
                try? await Task.sleep(for: .seconds(8))
                if Task.isCancelled { return }
            }
            URLProtocol.registerClass(LibraryTestFixture.self)
            if ProcessInfo.processInfo.arguments.contains("--test-moderation") {
                prefs = (try? await api.moderation()) ?? .guest
            }
            viewer = ProcessInfo.processInfo.arguments.contains("--test-signed-out") ? nil : LibraryTestFixture.actor
            ready = true
            return
        }
        #endif
        ready = false
        problem = nil
        do {
            #if SKIP
            try migrateAndroidSession(Self.key)
            #elseif os(iOS)
            #if DEBUG
            let environment = CurrentsAPI.staging ? "staging" : "production"
            if try Keychain.shared.string(forKey: CurrentsAPI.shareEnvironmentKey) != environment {
                try Keychain.shared.set(environment, forKey: CurrentsAPI.shareEnvironmentKey, access: .unlockedThisDeviceOnly)
            }
            #endif
            if !CurrentsAPI.staging { try migrateShareCredential() }
            #endif
            deletionReceipt = try Keychain.shared.string(forKey: Self.key + ".deletion")
            guard let stored = try Keychain.shared.string(forKey: Self.key) else {
                ready = true
                return
            }
            try await open(stored, persist: false)
        } catch APIError.unauthorized {
            do { try forget() } catch { problem = "Unlock your device to access your session." }
        } catch {
            problem = "Could not restore your session. Check your connection and try again."
        }
    }

    func open(_ value: String, persist: Bool, expectedDID: String? = nil) async throws {
        let client = CurrentsAPI(token: value)
        let account = try await client.me()
        let moderation = try await client.moderation()
        if let expectedDID, account.did != expectedDID || viewer?.did != expectedDID {
            throw AppProblem(message: "Please sign in with the same account to update its permissions.")
        }
        if persist { try Keychain.shared.set(value, forKey: Self.key, access: .unlockedThisDeviceOnly) }
        token = value
        prefs = moderation
        viewer = account
        ready = true
        problem = nil
    }

    #if os(iOS)
    // The released iOS share extension used a protected App Group file.
    // Move it once, after Keychain storage succeeds, and only for the production service.
    private func migrateShareCredential() throws {
        let legacyKey = "CAPAWESOME_SECURE_PREFERENCES_currents_auth_token"
        let oldToken = try Keychain.shared.string(forKey: legacyKey)
        let file = legacyFile
        var candidate = oldToken
        if let file, FileManager.default.fileExists(atPath: file.path) {
            let fields = try? JSONDecoder().decode([String: String].self, from: Data(contentsOf: file))
            if let fields, ["https://currents.is", "https://api.currents.is"].contains(fields["apiUrl"] ?? "https://currents.is") {
                candidate = oldToken ?? fields["token"]
            } else {
                candidate = nil
            }
        }
        if try Keychain.shared.string(forKey: Self.key) == nil, let candidate, !candidate.isEmpty {
            try Keychain.shared.set(candidate, forKey: Self.key, access: .unlockedThisDeviceOnly)
        }
        try clearLegacyCredential()
    }

    private var legacyFile: URL? {
        FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: "group.is.currents.app")?
            .appendingPathComponent("auth.json")
    }

    private func clearLegacyCredential() throws {
        if let file = legacyFile, FileManager.default.fileExists(atPath: file.path) {
            try FileManager.default.removeItem(at: file)
        }
        try Keychain.shared.removeValue(forKey: "CAPAWESOME_SECURE_PREFERENCES_currents_auth_token")
    }
    #endif

    private func clearCredential() throws {
        #if os(iOS) && DEBUG && targetEnvironment(simulator)
        if LibraryTestFixture.enabled { return }
        #endif
        #if SKIP
        try clearLegacyAndroidSession()
        #elseif os(iOS)
        if !CurrentsAPI.staging { try clearLegacyCredential() }
        #endif
        try Keychain.shared.removeValue(forKey: Self.key)
    }

    func setDeletionReceipt(_ value: String?) throws {
        deletionReceipt = value
        #if os(iOS) && DEBUG && targetEnvironment(simulator)
        if LibraryTestFixture.enabled { return }
        #endif
        if let value {
            try Keychain.shared.set(value, forKey: Self.key + ".deletion", access: .unlockedThisDeviceOnly)
        } else {
            try Keychain.shared.removeValue(forKey: Self.key + ".deletion")
        }
    }

    func forget() throws {
        try clearCredential()
        token = nil
        viewer = nil
        prefs = .guest
        problem = nil
        ready = true
    }

    func signOut() async throws {
        let client = api
        try forget()
        _ = try? await client.request("/oauth/logout")
    }

    func message(for error: Error) -> String {
        if let failure = error as? APIError {
            switch failure {
            case .unauthorized:
                do { try forget() } catch { problem = "Could not clear the expired session." }
                return "Your session expired. Sign in again."
            case .subscriptionChanged: return "Your subscription changed. Review the cancellation details and confirm again."
            case .expiredDeletionReceipt: return "This device can no longer check deletion status."
            case .expiredCursor: return "This feed has refreshed. Load the latest images."
            case .scopeMissing: return "Sign in again to grant Currents the permissions it needs."
            }
        }
        if let failure = error as? AppProblem { return failure.message }
        return "Could not reach Currents. Check your connection and try again."
    }
}
