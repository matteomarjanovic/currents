// Used only by the adaptive-library UI test on a simulator with no signed-in account.
#if os(iOS) && DEBUG && targetEnvironment(simulator)
import UIKit

final class LibraryTestFixture: URLProtocol {
    static let enabled = ProcessInfo.processInfo.arguments.contains("--test-library")
    static let actor = Actor(did: "did:example:library", handle: "library.example", avatar: "https://preview.example.invalid/0", displayName: "Library")

    private static let root = "at://did:example:library/is.currents.feed.collection/"
    private static let image: [String: Any] = [
        "uri": "at://did:example:library/is.currents.feed.save/1",
        "author": ["did": "did:example:library", "handle": "library.example"],
        "content": ["imageUrl": "https://preview.example.invalid/1", "blobCid": "preview", "width": 300, "height": 450, "alt": "Sample poster"]
    ]

    override class func canInit(with request: URLRequest) -> Bool {
        enabled && ["currents.is", "preview.example.invalid"].contains(request.url?.host ?? "")
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else { return }
        let mime: String
        let data: Data
        if url.host == "preview.example.invalid" {
            mime = "image/png"
            data = UIGraphicsImageRenderer(size: CGSize(width: 40, height: 40)).pngData { context in
                let colors: [UIColor] = [.systemCyan, .systemIndigo, .systemTeal, .systemOrange]
                colors[Int(url.lastPathComponent) ?? 0].setFill()
                context.fill(CGRect(x: 0, y: 0, width: 40, height: 40))
            }
        } else {
            mime = "application/json"
            let payload: [String: Any]
            switch url.lastPathComponent {
            case "is.currents.feed.getActorCollections":
                let root = Self.root
                var collections: [[String: Any]] = ["Architecture", "Typography", "Posters", "Streets", "Maps", "Books", "Letters"].enumerated().map { index, name in
                    ["uri": root + String(index), "name": name, "saveCount": 12,
                     "previews": (0..<4).map { ["url": "https://preview.example.invalid/\(($0 + index) % 4)"] }]
                }
                collections.append(["uri": root + "section", "name": "Interiors", "parentUri": root + "0"])
                payload = ["collections": collections]
            case "is.currents.feed.getFeed":
                let value = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?
                    .first(where: { $0.name == "personalized" })?.value
                let name = value == "1" ? "Personal" : value == "-1" ? "New worlds" : "General"
                var image = Self.image
                var content = image["content"] as? [String: Any] ?? [:]
                content["alt"] = name + " poster"
                image["content"] = content
                payload = ["feed": [image]]
            case "is.currents.feed.getLibrarySaves": payload = ["saves": [Self.image]]
            case "is.currents.feed.getSaves": payload = ["saves": [Self.image]] // TAP has yet to index the new memberships.
            case "save-suggestions": payload = ["suggestions": [Self.image["uri"] as! String: Self.root + "1"]]
            case "preferences": payload = ["defaultFeed": "general", "saveSuggestionMode": "recommended"]
            case "collection": payload = ["uri": Self.root + "new"]
            case "resave": payload = ["uri": "at://did:example:library/is.currents.feed.save/new-" + UUID().uuidString]
            default: payload = ["saves": []]
            }
            data = (try? JSONSerialization.data(withJSONObject: payload)) ?? Data()
        }
        let status = request.httpMethod == "DELETE" ? (url.lastPathComponent.hasPrefix("new-") ? 204 : 404) : 200
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil,
                                       headerFields: ["Content-Type": mime])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        if status != 204 { client?.urlProtocol(self, didLoad: data) }
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
#endif
