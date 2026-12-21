import Security
import SwiftUI
import UniformTypeIdentifiers

final class ShareViewController: UIViewController {
    private let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    private var finished = false

    override func viewDidLoad() {
        super.viewDidLoad()
        let input = (extensionContext?.inputItems as? [NSExtensionItem] ?? []).flatMap { $0.attachments ?? [] }
        let root = SharedUploadView(api: Self.client(), providers: input, directory: directory) { [weak self] in
            self?.finish()
        }
        let host = UIHostingController(rootView: root)
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
    }

    private func finish() {
        guard !finished else { return }
        finished = true
        try? FileManager.default.removeItem(at: directory)
        extensionContext?.completeRequest(returningItems: [])
    }

    deinit { try? FileManager.default.removeItem(at: directory) }

    private static func client() -> CurrentsAPI? {
        guard let token = keychainString(CurrentsAPI.sessionKey) else { return nil }
        return CurrentsAPI(token: token)
    }

    nonisolated static func keychainString(_ key: String) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrAccount as String: key,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var result: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &result) == errSecSuccess,
              let data = result as? Data, let token = String(data: data, encoding: .utf8), !token.isEmpty
        else { return nil }
        return token
    }
}
