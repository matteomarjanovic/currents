// Used only by the adaptive-library UI test on a simulator with no signed-in account.
#if os(iOS) && DEBUG && targetEnvironment(simulator)
import UIKit

final class LibraryTestFixture: URLProtocol {
    static let enabled = ProcessInfo.processInfo.arguments.contains("--test-library")
    static let slowStart = ProcessInfo.processInfo.arguments.contains("--test-slow-start")
    static let actor = Actor(did: "did:example:library", handle: "library.example", avatar: "https://preview.example.invalid/0", displayName: "Library")

    private static var uploadAttempts: [String] = []
    private static var recentSearches = [
        ["q": "ocean waves"], ["q": "woodland"], ["q": "ocean", "color": "#0284c7"],
        ["q": "", "color": "#df7653"]
    ]
    private static var blocked = false
    private static var applePurchased = ProcessInfo.processInfo.arguments.contains("--test-subscribed")
    private static let root = "at://did:example:library/is.currents.feed.collection/"
    private static let importLock = NSLock()
    private static var importID = ""
    private static var importCollections = 0
    private static var importJobs = 0
    private static var importStatusReads = 0
    private static var importRetried = false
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
        if url.host == "preview.example.invalid", let photo = profilePreviewPhoto(url.lastPathComponent) {
            mime = "image/webp"
            data = photo
        } else if url.host == "preview.example.invalid" {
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
            let testingPinterest = ProcessInfo.processInfo.arguments.contains("--test-pinterest-import")
            let testingInspector = ProcessInfo.processInfo.arguments.contains("--test-organize-inspector")
            let actorQuery = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                .queryItems?.first(where: { $0.name == "actor" })?.value
            let friend: [String: Any] = ["did": "did:example:friend", "handle": "friend.example",
                "displayName": "Casey", "avatar": "https://preview.example.invalid/casey",
                "banner": "https://preview.example.invalid/casey-banner", "pronouns": "she/her",
                "description": "Finding green spaces and quiet corners in the city.",
                "followersCount": 2, "followsCount": 4]
            switch url.lastPathComponent {
            case "me":
                payload = ["did": Self.actor.did, "handle": Self.actor.handle, "avatar": Self.actor.avatar ?? ""]
            case "extract-images":
                let single = requestBody().map { String(decoding: $0, as: UTF8.self).contains("single") } ?? false
                payload = ["images": (single ? ["1"] : ["1", "2", "3", "1"]).map { "https://preview.example.invalid/" + $0 }]
            case "save" where ProcessInfo.processInfo.arguments.contains("--test-upload"):
                let form = requestBody().map { String(decoding: $0, as: UTF8.self) } ?? ""
                if ProcessInfo.processInfo.arguments.contains("--test-share") {
                    let local = ProcessInfo.processInfo.arguments.contains("--test-share-photos")
                    if ProcessInfo.processInfo.arguments.contains("--test-share-text") {
                        if !form.contains("https://example.com/single") || !form.contains(Self.root + "new") { statusOverride = 400 }
                    } else if local {
                        if !form.contains("Content-Type: image/") || !form.contains("nudity") || !form.contains(Self.root + "section") { statusOverride = 400 }
                    } else if !form.contains("https://example.com/gallery") || !form.contains("https://preview.example.invalid/2") ||
                                !form.contains("Glazed teapot") || !form.contains("Morning tea") { statusOverride = 400 }
                } else if form.contains("filename=\"photo\"") {
                    if !form.contains("Content-Type: image/") { statusOverride = 400 }
                } else if form.contains("example.com/single") {
                    // Keep the mock request in flight for the sheet dismissal test.
                    Thread.sleep(forTimeInterval: 4)
                    if !form.contains(Self.root + "new") { statusOverride = 400 }
                } else {
                    let first = form.contains("invalid/1")
                    Self.uploadAttempts.append(first ? "1" : "2")
                    if !form.contains("https://preview.example.invalid/") || !form.contains("example.com") ||
                        !form.contains("nudity") || !form.contains(Self.root + "section") ||
                        first != form.contains("Blue poster") { statusOverride = 400 }
                    else if Self.uploadAttempts == ["1", "2"] { statusOverride = 429 }
                    else if Self.uploadAttempts != ["1"] && Self.uploadAttempts != ["1", "2", "2"] { statusOverride = 400 }
                }
                payload = ["uri": "at://did:example:library/is.currents.feed.save/added"]
            case "deactivate" where url.path == "/api/account/deactivate":
                statusOverride = 204
                payload = [:]
            case "delete" where url.path == "/api/account/delete":
                let options = requestBody().flatMap { try? JSONDecoder().decode([String: Bool].self, from: $0) }
                let subscribed = !ProcessInfo.processInfo.arguments.contains("--test-color-trial")
                statusOverride = options?["deletePdsData"] == true && options?["cancelSupporter"] == subscribed ? 202 : 400
                payload = ["receipt": "test-receipt"]
            case "deletion-status":
                let receipt = requestBody().flatMap { try? JSONDecoder().decode([String: String].self, from: $0) }
                statusOverride = receipt?["receipt"] == "test-receipt" ? 200 : 400
                payload = ["status": ProcessInfo.processInfo.arguments.contains("--test-deletion-pending") ? "pending" : "complete"]
            case _ where url.path == "/api/recent-searches" || url.path == "/api/recent-searches/remove":
                if request.httpMethod != "GET" { statusOverride = 204 }
                if request.httpMethod == "DELETE" {
                    Self.recentSearches = []
                } else if request.httpMethod == "POST", let data = requestBody(),
                          let query = try? JSONDecoder().decode([String: String].self, from: data) {
                    Self.recentSearches.removeAll { $0 == query }
                    if url.lastPathComponent == "recent-searches" { Self.recentSearches.insert(query, at: 0) }
                }
                payload = ["entries": Self.recentSearches,
                           "queries": Self.recentSearches.filter { $0["color"] == nil }.compactMap { $0["q"] }]
            case "is.currents.feed.searchCollections":
                let params = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
                if params.contains(URLQueryItem(name: "limit", value: "3")) &&
                    !params.contains(URLQueryItem(name: "autocomplete", value: "true")) { statusOverride = 400 }
                let name = params.contains(URLQueryItem(name: "q", value: "cas")) ? "Cassette covers" : "Ocean photography"
                payload = ["collections": [["uri": Self.root + "ocean", "name": name,
                    "previews": [["url": "https://preview.example.invalid/3"]]]]]
            case "com.atproto.moderation.createReport":
                let report = requestBody().flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
                let subject = report?["subject"] as? [String: String]
                if subject?["$type"] != "com.atproto.admin.defs#repoRef" || subject?["did"] != "did:example:friend" ||
                    report?["reason"] as? String != "• Spam or scams\n• Impersonation\n\nTest account report" {
                    statusOverride = 400
                }
                payload = ["id": 1]
            case "block" where ProcessInfo.processInfo.arguments.contains("--test-block-permission"):
                statusOverride = 403
                payload = ["error": "ScopeMissing"]
            case "block" where url.path == "/api/block":
                Self.blocked = true
                payload = ["uri": "at://did:example:library/is.currents.graph.block/test"]
            case "test" where url.path == "/api/block/test":
                Self.blocked = false
                statusOverride = 204
                payload = [:]
            case "is.currents.graph.getBlocks":
                var blockedActor = friend
                blockedActor["uri"] = "at://did:example:library/is.currents.graph.block/test"
                payload = ["blocks": Self.blocked ? [blockedActor] : []]
            case "is.currents.actor.searchActors": payload = ["actors": [friend]]
            case "is.currents.graph.getFollowers": payload = ["followers": [friend]]
            case "is.currents.graph.getFollows": payload = ["follows": [friend]]
            case "is.currents.actor.getProfile" where actorQuery == "did:example:friend":
                payload = friend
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
                           "pronouns": "they/them", "banner": "https://preview.example.invalid/banner",
                           "website": "https://library.example", "followersCount": 1, "followsCount": 1]
            case "is.currents.feed.getActorCollections" where actorQuery == "did:example:friend":
                let root = "at://did:example:friend/is.currents.feed.collection/"
                payload = ["collections": [
                    ["uri": root + "1", "name": "City gardens", "saveCount": 12,
                     "previews": ["fern", "poppies", "moss", "blossoms"].map { ["url": "https://preview.example.invalid/" + $0] }],
                    ["uri": root + "2", "name": "Quiet corners", "saveCount": 8,
                     "previews": ["1", "3", "interior", "2"].map { ["url": "https://preview.example.invalid/" + $0] }]
                ]]
            case "is.currents.feed.getActorCollections":
                let root = Self.root
                var collections: [[String: Any]] = ["Architecture", "Typography", "Posters", "Streets", "Maps", "Books", "Letters"].enumerated().map { index, name in
                    ["uri": root + String(index), "name": reloaded && index == 0 ? "Architecture refreshed" : name,
                     "saveCount": 12, "sectionCount": index == 0 ? 9 : 0,
                     "lastSavedAt": index == 1 ? "2026-12-01T10:00:00Z" : "2026-11-30T10:00:00Z",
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
            case "prefs" where url.path == "/api/moderation/prefs":
                if request.httpMethod == "PUT" {
                    let settings = requestBody().flatMap { try? JSONDecoder().decode([String: String].self, from: $0) }
                    statusOverride = settings?.count == 1 && settings?["aiGenerated"] != nil ? 204 : 400
                }
                let mixed = ProcessInfo.processInfo.arguments.contains("--test-mixed-preferences")
                payload = ["porn": mixed ? "show" : "hide", "sexual": "hide", "nudity": "hide",
                           "graphicMedia": mixed ? "blur" : "hide", "aiGenerated": "show"]
            case "is.currents.feed.getFeed" where ProcessInfo.processInfo.arguments.contains("--test-moderation"):
                var flagged = Self.saves("Sensitive example", count: 1)[0]
                flagged["uri"] = Self.root + "sensitive"
                flagged["labels"] = [["val": "currents-nsfw-suspected"]]
                var pending = Self.saves("Pending violence", count: 1)[0]
                pending["uri"] = Self.root + "pending"
                pending["viewer"] = ["suspected": true, "suspectedCategories": ["violence"]]
                var ai = Self.saves("Pending AI", count: 1)[0]
                ai["uri"] = Self.root + "ai"
                ai["viewer"] = ["suspected": true, "suspectedCategories": ["ai-generated"]]
                payload = ["feed": [Self.image, flagged, pending, ai]]
            case "is.currents.feed.getFeed":
                if !reloaded && Self.slowStart {
                    Thread.sleep(forTimeInterval: 5)
                } else if reloaded && ProcessInfo.processInfo.arguments.contains("--test-slow-refresh") {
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
            case "is.currents.feed.searchSaves", "is.currents.feed.searchLibrarySaves", "is.currents.feed.searchSavesByColor":
                let args = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
                let query = args.first { $0.name == "q" }?.value ?? ""
                let collections = args.filter { $0.name == "collections" }.compactMap { $0.value }
                if url.lastPathComponent == "is.currents.feed.searchSavesByColor" {
                    let color = args.first { $0.name == "color" }?.value
                    let library = args.contains { $0.name == "library" && $0.value == "true" }
                    let name = library && query.isEmpty ? "Blue library result" : !library && query == "ocean" ? "Blue ocean result" : ""
                    if !library && color == "#df7653" && query.isEmpty {
                        payload = ["saves": Self.saves("Coral result", count: 1)]
                    } else {
                        payload = ["saves": color == "#0284c7" && !name.isEmpty ? Self.saves(name, count: 1) : []]
                    }
                } else if url.lastPathComponent == "is.currents.feed.searchLibrarySaves" {
                    let valid = query == "poster" && Set(collections) == Set([Self.root + "section", Self.root + "1"])
                    payload = ["saves": valid ? Self.saves("Filtered poster result", count: 1) : []]
                } else {
                    payload = ["saves": query == "ocean" ? Self.saves("Ocean result", count: 1) : []]
                }
            case "is.currents.feed.getLibrarySaves":
                payload = ["saves": Self.saves(reloaded ? "Library refreshed" : "Sample poster", count: 32)]
            case "is.currents.feed.findSimilarInLibrary":
                let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
                let valid = query?.contains { $0.name == "uri" && $0.value == Self.image["uri"] as? String } == true
                payload = ["saves": valid ? Self.saves("Similar poster", count: 1) : []]
            case "is.currents.feed.getUnsortedSaves":
                payload = ["saves": Self.saves(reloaded ? "Unsorted refreshed" : "Unsorted image", count: 12)]
            case "is.currents.feed.getRelatedSaves" where testingInspector:
                var related = Self.saves("Related poster", count: 1)[0]
                related["uri"] = "at://did:example:friend/is.currents.feed.save/related"
                related["author"] = ["did": "did:example:friend", "handle": "friend.example"]
                payload = ["saves": [related]]
            case "is.currents.feed.getCollectionSaves":
                let collection = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                    .queryItems?.first(where: { $0.name == "collection" })?.value
                if let collection, collection == Self.root + "0" || collection == Self.root + "section" {
                    let isRoot = collection == Self.root + "0"
                    var images = Self.saves(isRoot ? "Architecture save" : "Interiors save", count: isRoot ? 98 : 1)
                    if testingInspector && isRoot {
                        var image = images[0]
                        var content = image["content"] as? [String: Any] ?? [:]
                        content["palette"] = ["#9B5740", "#DDBFA1"]
                        content["attribution"] = ["credit": "Sample photographer"]
                        image["content"] = content
                        image["text"] = "A note about the building"
                        image["originUrl"] = "https://architecture.example/poster"
                        image["createdAt"] = "2026-12-01T10:00:00Z"
                        image["viewer"] = ["saves": [["collectionUri": collection, "saveUri": image["uri"] as! String]]]
                        images[0] = image
                    }
                    payload = [
                        "collection": ["uri": collection, "name": isRoot ? "Architecture" : "Interiors",
                                       "saveCount": isRoot ? (reloaded ? 124 : 123) : 1],
                        "saves": images
                    ]
                } else if let collection, collection == "at://did:example:friend/is.currents.feed.collection/1" {
                    payload = [
                        "collection": ["uri": collection, "name": "City gardens", "cid": "fixture-garden-cid", "previews": [["url": "https://preview.example.invalid/2"]]],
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
            case "account" where url.path == "/api/apple/account":
                payload = ["appAccountToken": "509fc12b-d9d1-411c-baa7-e72c85faf895"]
            case "transactions" where url.path == "/api/apple/transactions":
                let fields = requestBody().flatMap { try? JSONDecoder().decode([String: String].self, from: $0) }
                let parts = fields?["signedTransactionInfo"]?.split(separator: ".") ?? []
                if parts.count == 3 {
                    var encoded = String(parts[1]).replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
                    while encoded.count % 4 != 0 { encoded.append("=") }
                    if let data = Data(base64Encoded: encoded),
                       let info = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                       info["environment"] as? String == "Xcode",
                       (info["appAccountToken"] as? String)?.lowercased() == "509fc12b-d9d1-411c-baa7-e72c85faf895",
                       info["productId"] as? String == "is.currents.app.pro.yearly" {
                        Self.applePurchased = true
                    }
                }
                statusOverride = Self.applePurchased ? 204 : 400
                payload = [:]
            case "status" where url.path == "/api/supporter/status" && ProcessInfo.processInfo.arguments.contains("--test-apple"):
                payload = ["subscribed": Self.applePurchased, "storeKit": true, "apple": Self.applePurchased, "polar": false]
            case "status" where url.path == "/api/supporter/status":
                let trial = ProcessInfo.processInfo.arguments.contains("--test-color-trial")
                payload = ["subscribed": !trial, "active": !trial, "colorTrialsLeft": trial ? 5 : 0]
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
            case "origin-url" where testingInspector:
                let body = requestBody().flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
                let valid = body?["originUrl"] is NSNull || body?["originUrl"] as? String == "https://design.example/poster"
                statusOverride = url.path == "/api/save/1/origin-url" && request.httpMethod == "PUT" && valid ? 204 : 400
                payload = [:]
            case "alt" where testingInspector:
                let form = requestBody().flatMap { String(data: $0, encoding: .utf8) }
                var fields = URLComponents()
                fields.percentEncodedQuery = form
                if url.path == "/api/save/1/alt" && request.httpMethod == "PUT" &&
                    fields.queryItems == [URLQueryItem(name: "alt", value: "Updated poster description")] {
                    payload = ["alt": "Updated poster description"]
                } else {
                    statusOverride = 400
                    payload = [:]
                }
            case "bulk": payload = ["applied": 1, "skipped": 0, "failed": 0]
            case "collection" where !testingPinterest:
                if ProcessInfo.processInfo.arguments.contains("--test-upload") {
                    let form = requestBody().map { String(decoding: $0, as: UTF8.self) } ?? ""
                    if !form.contains("description=Design%20ideas") || !form.contains("parent=&") { statusOverride = 400 }
                }
                payload = ["uri": Self.root + "new"]
            case "favourite": payload = ["uri": "at://did:example:library/is.currents.graph.favourite/fixture-star"]
            case "resave": payload = ["uri": "at://did:example:library/is.currents.feed.save/new-" + UUID().uuidString]
            default:
                if testingPinterest && (url.path.hasPrefix("/api/import/") || url.path == "/api/collection") {
                    let result = pinterestResponse(url)
                    statusOverride = result.status
                    payload = result.payload
                } else {
                    payload = ["saves": []]
                }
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

    private func profilePreviewPhoto(_ key: String) -> Data? {
        guard ProcessInfo.processInfo.arguments.contains("--test-profile-preview"),
              let name = ["banner": "afternoon-room", "0": "two-tawny-owls",
                          "1": "letterpress", "2": "glazed-teapot", "3": "indigo-building",
                          "casey": "cat-in-sunlight", "casey-banner": "golden-woods",
                          "fern": "fern", "poppies": "field-poppies", "moss": "lit-moss",
                          "blossoms": "feed-blossoms", "interior": "feed-interior"][key] else { return nil }
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        return try? Data(contentsOf: root.appendingPathComponent("frontend/static/landing/\(name).webp"))
    }

    private func pinterestResponse(_ url: URL) -> (status: Int, payload: [String: Any]) {
        Self.importLock.lock()
        defer { Self.importLock.unlock() }
        let board = ["id": "design", "name": "Design archive", "pinCount": 3, "url": "/sample/design/"] as [String: Any]
        let other = ["id": "travel", "name": "Travel", "pinCount": 4, "url": "/sample/travel/"] as [String: Any]
        let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        switch url.path {
        case "/api/import/pinterest/boards":
            guard query.contains(where: { $0.name == "username" && $0.value == "https://www.pinterest.com/sample/" }) else { return (400, [:]) }
            return (200, ["username": "sample", "boards": [board, other]])
        case "/api/import/pinterest/sections":
            guard query.contains(where: { $0.name == "boardId" && $0.value == "design" }) else { return (400, [:]) }
            return (200, ["sections": [["id": "type", "title": "Type", "url": "/sample/design/type/"]]])
        case "/api/collection":
            guard let body = requestBody(), let form = String(data: body, encoding: .utf8) else { return (400, [:]) }
            var components = URLComponents()
            components.percentEncodedQuery = form
            let name = components.queryItems?.first(where: { $0.name == "name" })?.value
            let parent = components.queryItems?.first(where: { $0.name == "parent" })?.value
            let root = Self.importCollections == 0 && name == "Design archive" && parent == ""
            let section = Self.importCollections == 1 && name == "Type" && parent == Self.root + "pinterest-root"
            guard root || section else { return (400, [:]) }
            Self.importCollections += 1
            return (200, ["uri": Self.root + (root ? "pinterest-root" : "pinterest-section")])
        case "/api/import/pinterest/jobs":
            guard let body = requestBody(),
                  let job = (try? JSONSerialization.jsonObject(with: body)) as? [String: Any],
                  let id = job["importSessionId"] as? String, UUID(uuidString: id) != nil,
                  job["pinterestBoardId"] as? String == "design", job["pinterestUsername"] as? String == "sample",
                  job["pinterestPinCount"] as? Int == 3 else { return (400, [:]) }
            if Self.importJobs == 0 {
                guard job["collectionUri"] as? String == Self.root + "pinterest-root",
                      job["filterSectionPins"] as? Bool == true,
                      job["pinterestBoardUrl"] as? String == "/sample/design/" else { return (400, [:]) }
                Self.importID = id
                Self.importJobs = 1
                return (502, [:]) // The server accepted this job before the response was lost.
            }
            guard Self.importJobs == 1, id == Self.importID,
                  job["collectionUri"] as? String == Self.root + "pinterest-section",
                  job["pinterestSectionId"] as? String == "type",
                  job["pinterestBoardUrl"] as? String == "/sample/design/type/",
                  job["filterSectionPins"] as? Bool == false else { return (400, [:]) }
            Self.importJobs = 2
            return (200, ["jobId": "section"])
        case "/api/import/sessions":
            let entries = Self.importID.isEmpty ? [] : [["sessionId": Self.importID, "username": "sample",
                                                        "startedAt": "2026-12-01T10:00:00Z"]]
            return (200, ["sessions": entries])
        case "/api/import/sessions/\(Self.importID)/retry":
            Self.importRetried = true
            return (200, ["retried": 1, "skipped": 0])
        case "/api/import/sessions/\(Self.importID)":
            let showProgress = Self.importJobs == 2 && !Self.importRetried && Self.importStatusReads < 4
            let showListing = showProgress && Self.importStatusReads == 0
            if Self.importJobs == 2 { Self.importStatusReads += 1 }
            let jobs: [[String: Any]] = (0..<Self.importJobs).map { index in
                if index == 1 && showProgress {
                    return ["jobId": "job-1", "boardName": "Design archive › Type",
                            "status": showListing ? "listing" : "running", "phase": showListing ? "listing" : "saving",
                            "queued": showListing ? 0 : 1, "running": 0, "done": 0, "failed": 0,
                            "listed": showListing ? NSNull() : 1, "missing": 0, "unsupported": 0,
                            "canRetry": false, "listingIncomplete": false, "outcome": ""]
                }
                let missing = index == 1 && !Self.importRetried
                return ["jobId": "job-\(index)", "boardName": index == 0 ? "Design archive" : "Design archive › Type",
                        "status": "done", "phase": "", "queued": 0, "running": 0,
                        "done": index == 1 && Self.importRetried ? 2 : 1, "failed": 0, "listed": 1,
                        "missing": missing ? 1 : 0, "unsupported": 0, "canRetry": missing,
                        "listingIncomplete": false, "outcome": missing ? "partial" : "complete"]
            }
            return (200, ["sessionId": Self.importID, "jobs": jobs])
        default:
            return (404, [:])
        }
    }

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
