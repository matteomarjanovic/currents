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

    private static func saves(_ title: String, count: Int) -> [[String: Any]] {
        (0..<count).map { index in
            var save = image
            var content = save["content"] as? [String: Any] ?? [:]
            save["uri"] = "at://did:example:library/is.currents.feed.save/\(index + 1)"
            content["alt"] = index == 0 ? title : "\(title) \(index + 1)"
            if index > 0 { content["blobCid"] = "preview-\(index + 1)" }
            save["content"] = content
            return save
        }
    }

    override class func canInit(with request: URLRequest) -> Bool {
        enabled && ["currents.is", "preview.example.invalid"].contains(request.url?.host ?? "")
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else { return }
        let mime: String
        let data: Data
        var statusOverride: Int?
        if url.host == "preview.example.invalid" {
            mime = "image/png"
            let portrait = url.lastPathComponent == "1" &&
                ProcessInfo.processInfo.arguments.contains("--test-organize-grids")
            let height = portrait ? 60 : 40
            data = UIGraphicsImageRenderer(size: CGSize(width: 40, height: height)).pngData { context in
                let colors: [UIColor] = [.systemCyan, .systemIndigo, .systemTeal, .systemOrange]
                colors[Int(url.lastPathComponent) ?? 0].setFill()
                context.fill(CGRect(x: 0, y: 0, width: 40, height: height))
            }
        } else {
            mime = "application/json"
            let payload: [String: Any]
            let reloaded = request.value(forHTTPHeaderField: "Cache-Control") == "no-cache"
            let testingImageActions = ProcessInfo.processInfo.arguments.contains("--test-organize-image-actions")
            switch url.lastPathComponent {
            case "is.currents.actor.getProfile", "profile":
                var name = "Library"
                if request.httpMethod == "PUT" {
                    if let body = requestBody(), let form = String(data: body, encoding: .utf8),
                       ["displayName": "Edited Library", "description": "Archive of printed matter",
                        "pronouns": "they/them", "website": "https://library.example"]
                        .allSatisfy({ form.contains("name=\"\($0.key)\"\r\n\r\n\($0.value)\r\n") }) {
                        name = "Edited Library"
                    } else {
                        statusOverride = 400
                    }
                }
                payload = ["did": Self.actor.did, "handle": Self.actor.handle, "displayName": name,
                           "avatar": Self.actor.avatar ?? "", "description": "Archive of printed matter",
                           "pronouns": "they/them", "website": "https://library.example"]
            case "is.currents.feed.getActorCollections":
                let root = Self.root
                var collections: [[String: Any]] = ["Architecture", "Typography", "Posters", "Streets", "Maps", "Books", "Letters"].enumerated().map { index, name in
                    ["uri": root + String(index), "name": reloaded && index == 0 ? "Architecture refreshed" : name,
                     "saveCount": 12, "sectionCount": index == 0 ? 9 : 0,
                     "previews": (0..<4).map { ["url": "https://preview.example.invalid/\(($0 + index) % 4)"] }]
                }
                collections.insert(["uri": root + "section", "name": "Interiors", "parentUri": root + "0",
                                    "previews": [["url": "https://preview.example.invalid/2"]]], at: 1)
                for index in 1...8 {
                    collections.append(["uri": root + "section-\(index)", "name": "Room \(index)", "parentUri": root + "0",
                                        "previews": [["url": "https://preview.example.invalid/3"]]])
                }
                for index in 8...49 {
                    collections.append(["uri": root + "\(index)", "name": "Collection \(index)"])
                }
                if let parent = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                    .queryItems?.first(where: { $0.name == "parent" })?.value {
                    collections = collections.filter { $0["parentUri"] as? String == parent }
                }
                payload = ["collections": collections]
            case "is.currents.graph.getFavouriteCollections":
                payload = ["collections": [[
                    "uri": "at://did:example:friend/is.currents.feed.collection/1",
                    "name": "City gardens",
                    "author": ["did": "did:example:friend", "handle": "friend.example", "displayName": "Friend"]
                ]]]
            case "is.currents.feed.getImageCollections":
                payload = ["collections": [
                    ["uri": "at://did:example:friend/is.currents.feed.collection/typography",
                     "cid": "fixture-collection-cid", "name": "Typography",
                     "author": ["did": "did:example:friend", "handle": "friend.example", "displayName": "Friend"],
                     "previews": [["url": "https://preview.example.invalid/3"]]],
                    ["uri": Self.root + "0", "cid": "fixture-own-cid", "name": "Architecture",
                     "author": ["did": Self.actor.did, "handle": Self.actor.handle]]
                ]]
            case "is.currents.feed.getFeed":
                if reloaded && ProcessInfo.processInfo.arguments.contains("--test-slow-refresh") {
                    Thread.sleep(forTimeInterval: 3)
                }
                let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
                if let collection = query.first(where: { $0.name == "collection" })?.value {
                    let title = collection.hasSuffix("/section") ? "Interiors recommendation" : "Garden recommendation"
                    let valid = !query.contains { $0.name == "personalized" } &&
                        query.contains { $0.name == "excludeSaved" && $0.value == "true" }
                    payload = ["feed": valid ? Self.saves(reloaded ? title + " refreshed" : title, count: 32) : []]
                } else {
                    let personal = query.contains { $0.name == "personalized" && $0.value == "1" }
                    let title = personal ? "Personal refreshed" : "General refreshed"
                    payload = ["feed": reloaded ? Self.saves(title, count: 1) : [Self.image]]
                }
            case "is.currents.feed.getLibrarySaves":
                payload = ["saves": Self.saves(reloaded ? "Library refreshed" : "Sample poster", count: 32)]
            case "is.currents.feed.findSimilarInLibrary":
                let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
                let valid = query?.contains { $0.name == "uri" && $0.value == Self.image["uri"] as? String } == true
                payload = ["saves": valid ? Self.saves("Similar poster", count: 1) : []]
            case "is.currents.feed.getUnsortedSaves":
                payload = ["saves": Self.saves(reloaded ? "Unsorted refreshed" : "Unsorted image", count: 12)]
            case "is.currents.feed.getCollectionSaves":
                let collection = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                    .queryItems?.first(where: { $0.name == "collection" })?.value
                if let collection, collection == Self.root + "0" || collection == Self.root + "section" {
                    let isRoot = collection == Self.root + "0"
                    payload = [
                        "collection": ["uri": collection, "name": isRoot ? "Architecture" : "Interiors",
                                       "saveCount": isRoot ? (reloaded ? 124 : 123) : 1],
                        "saves": Self.saves(isRoot ? "Architecture save" : "Interiors save", count: isRoot ? 98 : 1)
                    ]
                } else if let collection, collection == "at://did:example:friend/is.currents.feed.collection/1" {
                    payload = [
                        "collection": ["uri": collection, "name": "City gardens", "previews": [["url": "https://preview.example.invalid/2"]]],
                        "saves": []
                    ]
                } else {
                    payload = ["saves": []]
                }
            case "is.currents.feed.getSaves":
                var image = Self.image
                if testingImageActions, let uri = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                    .queryItems?.first(where: { $0.name == "uris" })?.value {
                    var memberships = [["collectionUri": Self.root + "0", "saveUri": uri]]
                    if uri.hasSuffix("/2") {
                        image = Self.saves("Architecture save", count: 2)[1]
                        memberships.append(["collectionUri": Self.root + "1", "saveUri": uri + "-typography"])
                    }
                    image["uri"] = uri
                    image["viewer"] = ["saves": memberships]
                }
                payload = ["saves": [image]] // TAP has yet to index newly written memberships.
            case "save-suggestions": payload = ["suggestions": [Self.image["uri"] as! String: Self.root + "1"]]
            case "preferences": payload = ["defaultFeed": "general", "saveSuggestionMode": "recommended"]
            case "social":
                payload = ["unseenCount": 1, "items": [
                    ["did": "did:example:friend", "handle": "friend.example", "displayName": "Casey",
                     "avatar": "https://preview.example.invalid/3", "youFollow": false],
                    ["did": "did:example:already-followed", "handle": "already-followed.example", "displayName": "Ari",
                     "avatar": "https://preview.example.invalid/2", "youFollow": true,
                     "followUri": "at://did:example:library/is.currents.graph.follow/existing-follow"]
                ]]
            case "follow": payload = ["uri": "at://did:example:library/is.currents.graph.follow/fixture-follow"]
            case "attribution": payload = ["updated": 1]
            case "bulk": payload = ["applied": 1, "skipped": 0, "failed": 0]
            case "collection": payload = ["uri": Self.root + "new"]
            case "favourite": payload = ["uri": "at://did:example:library/is.currents.graph.favourite/fixture-star"]
            case "resave": payload = ["uri": "at://did:example:library/is.currents.feed.save/new-" + UUID().uuidString]
            default: payload = ["saves": []]
            }
            data = (try? JSONSerialization.data(withJSONObject: payload)) ?? Data()
        }
        let canDelete = url.lastPathComponent.hasPrefix("new-") || url.path == "/api/favourite/fixture-star" ||
            url.path == "/api/follow/fixture-follow" ||
            (url.path.hasPrefix("/api/save/") && (ProcessInfo.processInfo.arguments.contains("--test-organize-bulk") ||
                ProcessInfo.processInfo.arguments.contains("--test-organize-image-actions")))
        let queueCollectionDelete = url.path.hasPrefix("/api/collection/") &&
            ProcessInfo.processInfo.arguments.contains("--test-collection-toolbar")
        let status = statusOverride ?? (request.httpMethod == "DELETE" ? (queueCollectionDelete ? 202 : canDelete ? 204 : 404) : 200)
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil,
                                       headerFields: ["Content-Type": mime])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        if status != 204 { client?.urlProtocol(self, didLoad: data) }
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}

    private func requestBody() -> Data? {
        if let body = request.httpBody { return body }
        guard let stream = request.httpBodyStream else { return nil }
        stream.open()
        defer { stream.close() }
        var buffer = [UInt8](repeating: 0, count: 1024)
        var body = Data()
        while true {
            let count = stream.read(&buffer, maxLength: 1024)
            if count < 0 { return nil }
            if count == 0 { return body }
            body.append(contentsOf: buffer.prefix(count))
        }
    }
}
#endif
