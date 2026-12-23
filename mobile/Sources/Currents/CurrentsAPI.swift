import Foundation
#if os(iOS) && !SKIP
import ImageIO
import UniformTypeIdentifiers
import UIKit
#endif

struct CurrentsAPI {
    let token: String?

    #if os(iOS) && DEBUG
    // Extensions run in a separate process and don't inherit the app's launch arguments.
    static let shareEnvironmentKey = "is.currents.app.debug-share-environment"
    #if SHARE_EXTENSION
    static let staging = ShareViewController.keychainString(shareEnvironmentKey) == "staging"
    #else
    static let staging = ProcessInfo.processInfo.arguments.contains("--staging")
    #endif
    #else
    static let staging = false
    #endif

    static let sessionKey = staging ? "is.currents.app.staging-session" : "is.currents.app.native-session"

    static func address(_ path: String, _ query: [URLQueryItem] = []) -> URL {
        var parts = URLComponents(string: staging ? "https://dev.currents.is" : "https://currents.is")!
        parts.path = path
        if !query.isEmpty {
            parts.queryItems = query
            parts.percentEncodedQuery = parts.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        }
        return parts.url!
    }

    static func callbackToken(_ url: URL, scheme: String) throws -> String {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.scheme == scheme, parts.host == "oauth-callback", parts.path.isEmpty,
              url.absoluteString.hasPrefix("\(scheme)://oauth-callback?"), parts.fragment == nil,
              let tokens = parts.queryItems?.filter({ $0.name == "token" }),
              tokens.count == 1, let value = tokens.first?.value, !value.isEmpty else {
            throw AppProblem(message: "The sign-in link was invalid. Please start again.")
        }
        return value
    }

    private static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        #if os(iOS) && DEBUG && targetEnvironment(simulator) && !SHARE_EXTENSION
        if LibraryTestFixture.enabled { config.protocolClasses = [LibraryTestFixture.self] }
        #endif
        config.httpShouldSetCookies = false
        config.timeoutIntervalForRequest = 30
        return URLSession(configuration: config)
    }()

    func request(_ path: String, query: [URLQueryItem] = [], method: String = "GET",
                 body: Data? = nil, type: String? = nil, reload: Bool = false) async throws -> Data {
        var req = URLRequest(url: Self.address(path, query))
        if reload {
            req.cachePolicy = .reloadIgnoringLocalCacheData
            req.setValue("no-cache", forHTTPHeaderField: "Cache-Control")
        }
        req.httpMethod = method
        req.httpBody = body
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let type { req.setValue(type, forHTTPHeaderField: "Content-Type") }
        let (data, response) = try await Self.session.data(for: req)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            if status == 409, path == "/api/apple/account" {
                throw AppProblem(message: "You already have a Supporter subscription.")
            }
            if status == 409, path == "/api/apple/transactions" {
                throw AppProblem(message: "This Apple purchase is linked to a different Currents account.")
            }
            if path == "/api/apple/transactions" && status != 401 {
                throw AppProblem(message: "Currents couldn’t verify the purchase yet. Try Restore purchases before subscribing again.")
            }
            if status == 401 { throw APIError.unauthorized }
            if status == 409, path == "/api/account/deactivate" {
                throw AppProblem(message: "Wait for pending imports or deletions to finish before deactivating your account.")
            }
            if status == 400, path == "/api/account/deletion-status" {
                throw APIError.expiredDeletionReceipt
            }
            if status == 409, path == "/api/account/delete",
               let fault = try? JSONDecoder().decode([String: String].self, from: data),
               fault["error"] == "ActiveSubscription" {
                throw APIError.subscriptionChanged
            }
            if status == 503, path == "/api/account/delete" {
                throw AppProblem(message: "We couldn’t verify your subscription with Polar. Your account hasn’t been deleted. Please try again.")
            }
            if path == "/api/import/pinterest/boards", [400, 403, 404, 502].contains(status),
               (response as? HTTPURLResponse)?.mimeType == "text/plain", let message = String(data: data, encoding: .utf8) {
                throw AppProblem(message: message.trimmingCharacters(in: .whitespacesAndNewlines))
            }
            if status == 400, let fault = try? JSONDecoder().decode([String: String].self, from: data),
               fault["error"] == "ExpiredCursor" { throw APIError.expiredCursor }
            if status == 403, let fault = try? JSONDecoder().decode([String: String].self, from: data),
               fault["error"] == "ScopeMissing" { throw APIError.scopeMissing }
            if status == 403, let fault = try? JSONDecoder().decode([String: String].self, from: data),
               fault["error"] == "SupporterRequired" {
                if path == "/xrpc/is.currents.feed.searchSavesByColor" {
                    throw AppProblem(message: "You’ve used your free color searches. You can still reuse colors you’ve already tried.")
                }
                throw AppProblem(message: "This feature is available to Currents supporters.")
            }
            let message: String
            switch status {
            case 403: message = "Your account does not have access to this action."
            case 404: message = "This item is no longer available."
            case 413: message = "Choose an image smaller than 20 MB."
            case 429: message = "Currents is busy. Try again in a moment."
            default: message = "Currents could not complete the request (\(status))."
            }
            throw AppProblem(message: message)
        }
        return data
    }

    #if !SHARE_EXTENSION
    func supporterStatus() async throws -> SupporterStatus {
        let data = try await request("/api/supporter/status", reload: true)
        return try JSONDecoder().decode(SupporterStatus.self, from: data)
    }
    #endif

    func me() async throws -> Actor {
        let data = try await request("/api/me")
        return try JSONDecoder().decode(Actor.self, from: data)
    }

    #if !SHARE_EXTENSION
    func profile(_ did: String) async throws -> Actor {
        let data = try await request("/xrpc/is.currents.actor.getProfile",
                                     query: [URLQueryItem(name: "actor", value: did)], reload: true)
        return try JSONDecoder().decode(Actor.self, from: data)
    }

    func updateProfile(fields: [String: String], photos: [String: URL]) async throws -> Actor {
        let boundary = UUID().uuidString
        var body = Data()
        for (key, value) in fields {
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(key)\"\r\n\r\n\(value)\r\n".utf8))
        }
        for (key, url) in photos {
            let bytes = try profileJPEG(url)
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(key)\"; filename=\"photo.jpg\"\r\nContent-Type: image/jpeg\r\n\r\n".utf8))
            body.append(bytes)
            body.append(Data("\r\n".utf8))
        }
        body.append(Data("--\(boundary)--\r\n".utf8))
        let data = try await request("/api/profile", method: "PUT", body: body,
                                     type: "multipart/form-data; boundary=\(boundary)")
        return try JSONDecoder().decode(Actor.self, from: data)
    }

    private func profileJPEG(_ url: URL) throws -> Data {
        #if SKIP
        let bytes = try prepareProfilePhoto(url.absoluteString)
        #elseif os(iOS)
        guard let source = CGImageSourceCreateWithURL(url as CFURL, nil),
              let thumbnail = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true,
                  kCGImageSourceCreateThumbnailWithTransform: true,
                  kCGImageSourceThumbnailMaxPixelSize: 1024
              ] as CFDictionary),
              let bytes = UIImage(cgImage: thumbnail).jpegData(compressionQuality: 0.85) else {
            throw AppProblem(message: "Could not read the selected photo.")
        }
        #else
        let bytes = try Data(contentsOf: url)
        #endif
        guard bytes.count <= 1_000_000 else { throw AppProblem(message: "Choose a smaller profile photo.") }
        return bytes
    }
    #endif

    func moderation() async throws -> Moderation {
        let data = try await request("/api/moderation/prefs", reload: true)
        return try JSONDecoder().decode(Moderation.self, from: data)
    }

    func collections(_ did: String, parent: String? = nil, reload: Bool = false) async throws -> [CollectionItem] {
        try await collectionPages("/xrpc/is.currents.feed.getActorCollections", actor: did, parent: parent, reload: reload)
    }

    #if !SHARE_EXTENSION
    func favouriteCollections(_ did: String) async throws -> [CollectionItem] {
        try await collectionPages("/xrpc/is.currents.graph.getFavouriteCollections", actor: did)
    }

    func addFavourite(_ collection: CollectionItem) async throws -> String {
        guard let cid = collection.cid, !cid.isEmpty else {
            throw AppProblem(message: "This collection is unavailable.")
        }
        let body = try JSONEncoder().encode(["subjectUri": collection.uri, "subjectCid": cid])
        let data = try await request("/api/favourite", method: "POST", body: body, type: "application/json")
        let record = try JSONDecoder().decode([String: String].self, from: data)
        guard let uri = record["uri"], !uri.isEmpty else {
            throw AppProblem(message: "Could not read the favourite.")
        }
        return uri
    }

    func removeFavourite(_ uri: String, viewerDID: String) async throws {
        guard let key = socialRecordKey(uri, viewerDID: viewerDID, collection: "favourite") else {
            throw AppProblem(message: "Could not identify this favourite.")
        }
        _ = try await request("/api/favourite/" + key, method: "DELETE")
    }

    func follow(_ did: String) async throws -> String {
        let body = try JSONEncoder().encode(["subject": did])
        let data = try await request("/api/follow", method: "POST", body: body, type: "application/json")
        let record = try JSONDecoder().decode([String: String].self, from: data)
        guard let uri = record["uri"], !uri.isEmpty else { throw AppProblem(message: "Could not read the follow.") }
        return uri
    }

    func unfollow(_ uri: String, viewerDID: String) async throws {
        guard let key = socialRecordKey(uri, viewerDID: viewerDID, collection: "follow") else {
            throw AppProblem(message: "Could not identify this follow.")
        }
        _ = try await request("/api/follow/" + key, method: "DELETE")
    }

    func socialRecordKey(_ uri: String, viewerDID: String, collection: String) -> String? {
        let prefix = "at://\(viewerDID)/is.currents.graph.\(collection)/"
        let key = String(uri.dropFirst(prefix.count))
        let allowed = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._~:-"
        guard uri.hasPrefix(prefix), !key.isEmpty, key != ".", key != ".." else { return nil }
        for character in key where !allowed.contains(character) { return nil }
        return key
    }
    #endif

    private func collectionPages(_ endpoint: String, actor: String, parent: String? = nil, reload: Bool = false) async throws -> [CollectionItem] {
        var result: [CollectionItem] = []
        var cursor: String?
        repeat {
            var query = [URLQueryItem(name: "actor", value: actor), URLQueryItem(name: "limit", value: "100")]
            if let parent { query.append(URLQueryItem(name: "parent", value: parent)) }
            if let cursor { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let data = try await request(endpoint, query: query, reload: reload)
            let page = try JSONDecoder().decode(CollectionsPage.self, from: data)
            result.append(contentsOf: page.collections)
            cursor = page.cursor
        } while cursor != nil && cursor != ""
        return result
    }

    #if !SHARE_EXTENSION
    func page(_ endpoint: String, query: [URLQueryItem], cursor: String?, limit: Int = 50, reload: Bool = false) async throws -> SavesPage {
        var items = query
        items.append(URLQueryItem(name: "limit", value: String(limit)))
        if let cursor { items.append(URLQueryItem(name: "cursor", value: cursor)) }
        let data = try await request("/xrpc/is.currents.feed." + endpoint, query: items, reload: reload)
        if endpoint == "getFeed" {
            let page = try JSONDecoder().decode(FeedPage.self, from: data)
            return SavesPage(saves: page.feed, cursor: page.cursor)
        }
        return try JSONDecoder().decode(SavesPage.self, from: data)
    }

    func resave(_ uri: String, destination: String) async throws -> Save.Membership {
        let json = try JSONEncoder().encode(["saveUri": uri, "collectionUri": destination])
        let data = try await request("/api/resave", method: "POST", body: json, type: "application/json")
        let record = try JSONDecoder().decode([String: String].self, from: data)
        guard let saveURI = record["uri"] else { throw AppProblem(message: "Could not read the saved image.") }
        return Save.Membership(collectionUri: destination, saveUri: saveURI)
    }

    func removeSave(_ saveURI: String, viewerDID: String) async throws {
        let key = try saveRecordKey(saveURI, viewerDID: viewerDID)
        _ = try await request("/api/save/" + key, method: "DELETE")
    }

    func updateSaveField(_ field: String, value: String, uri: String, viewerDID: String) async throws {
        let key = try saveRecordKey(uri, viewerDID: viewerDID)
        var form = URLComponents()
        form.queryItems = [URLQueryItem(name: field, value: value)]
        let encoded = (form.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
        _ = try await request("/api/save/" + key + "/" + field, method: "PUT", body: Data(encoded.utf8),
                              type: "application/x-www-form-urlencoded")
    }

    func updateSaveURL(_ url: String?, uri: String, viewerDID: String) async throws {
        let key = try saveRecordKey(uri, viewerDID: viewerDID)
        let data = try JSONEncoder().encode(["originUrl": url])
        _ = try await request("/api/save/" + key + "/origin-url", method: "PUT",
                              body: data, type: "application/json")
    }

    func updateSaveSource(_ ref: Save.RecordRef?, uri: String, viewerDID: String) async throws {
        let key = try saveRecordKey(uri, viewerDID: viewerDID)
        let data: Data
        if let ref { data = try JSONEncoder().encode(["originAtprotoRef": ref]) }
        else { data = Data("{\"originAtprotoRef\":null}".utf8) }
        _ = try await request("/api/save/" + key + "/origin-atproto-ref", method: "PUT",
                              body: data, type: "application/json")
    }

    private func saveRecordKey(_ saveURI: String, viewerDID: String) throws -> String {
        let prefix = "at://\(viewerDID)/is.currents.feed.save/"
        guard saveURI.hasPrefix(prefix) else { throw AppProblem(message: "This save does not belong to your account.") }
        let key = String(saveURI.dropFirst(prefix.count))
        guard !key.isEmpty, key != ".", key != ".." else { throw AppProblem(message: "Could not identify this save.") }
        for character in key where !"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._~:-".contains(character) {
            throw AppProblem(message: "Could not identify this save.")
        }
        return key
    }

    struct BulkLabelsResult: Decodable {
        let applied: Int
        let skipped: Int
        let failed: Int
    }

    func addLabels(_ labels: [String], to saves: [Save], viewerDID: String) async throws -> BulkLabelsResult {
        let keys = try saves.map { try saveRecordKey($0.uri, viewerDID: viewerDID) }
        let body = try JSONEncoder().encode(["rkeys": keys, "labels": labels])
        let data = try await request("/api/save/labels/bulk", method: "PUT", body: body, type: "application/json")
        return try JSONDecoder().decode(BulkLabelsResult.self, from: data)
    }

    func updateAttribution(blobCID: String, credit: String, license: String, url: String) async throws {
        var form = URLComponents()
        form.queryItems = [URLQueryItem(name: "blob_cid", value: blobCID),
                           URLQueryItem(name: "attribution_credit", value: credit),
                           URLQueryItem(name: "attribution_license", value: license),
                           URLQueryItem(name: "attribution_url", value: url)]
        let encoded = (form.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
        _ = try await request("/api/save/attribution", method: "PUT", body: Data(encoded.utf8),
                              type: "application/x-www-form-urlencoded")
    }
    #endif

    func createCollection(_ name: String, parent: String, description: String = "") async throws -> CollectionItem {
        var form = URLComponents()
        form.queryItems = [URLQueryItem(name: "name", value: name), URLQueryItem(name: "parent", value: parent),
                           URLQueryItem(name: "description", value: description)]
        let encoded = (form.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
        let data = try await request("/api/collection", method: "POST", body: Data(encoded.utf8),
                                     type: "application/x-www-form-urlencoded")
        let record = try JSONDecoder().decode([String: String].self, from: data)
        guard let uri = record["uri"] else { throw AppProblem(message: "Could not read the new collection.") }
        return CollectionItem(uri: uri, name: name, parentUri: parent.isEmpty ? nil : parent,
                              saveCount: 0, description: description.isEmpty ? nil : description)
    }

    private struct CollectionPin: Encodable {
        let collectionUri: String
        let pinned: Bool
    }

    #if !SHARE_EXTENSION
    func setCollectionPinned(_ uri: String, pinned: Bool) async throws {
        let body = try JSONEncoder().encode(CollectionPin(collectionUri: uri, pinned: pinned))
        _ = try await request("/api/collections/pinned", method: "PUT", body: body, type: "application/json")
    }

    func moveCollection(_ collection: CollectionItem, into parent: String, viewerDID: String) async throws {
        try await updateCollection(collection.uri, name: collection.name, description: collection.description ?? "",
                                   parent: parent, viewerDID: viewerDID)
    }

    func updateCollection(_ uri: String, name: String, description: String, parent: String? = nil, viewerDID: String) async throws {
        let key = try collectionRecordKey(uri, viewerDID: viewerDID)
        var fields = ["name": name, "description": description]
        if let parent { fields["parent"] = parent }
        let body = try JSONEncoder().encode(fields)
        _ = try await request("/api/collection/" + key, method: "PUT", body: body, type: "application/json")
    }

    func deleteCollection(_ uri: String, viewerDID: String) async throws {
        let key = try collectionRecordKey(uri, viewerDID: viewerDID)
        _ = try await request("/api/collection/" + key, method: "DELETE")
    }

    private func collectionRecordKey(_ uri: String, viewerDID: String) throws -> String {
        let prefix = "at://\(viewerDID)/is.currents.feed.collection/"
        let key = String(uri.dropFirst(prefix.count))
        guard uri.hasPrefix(prefix), !key.isEmpty, key != ".", key != ".." else {
            throw AppProblem(message: "This collection does not belong to your account.")
        }
        for character in key where !"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._~:-".contains(character) {
            throw AppProblem(message: "Could not identify this collection.")
        }
        return key
    }
    #endif

    func upload(file: URL?, remote: String, alt: String, note: String, destination: String, origin: String = "", labels: [String] = []) async throws {
        let boundary = UUID().uuidString
        var body = Data()
        let fields = ["collection": destination, "alt": alt, "title": note, "imageUrl": remote, "url": origin, "labels": labels.joined(separator: ",")]
        for (key, value) in fields {
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(key)\"\r\n\r\n\(value)\r\n".utf8))
        }
        if let file {
            #if SKIP
            let bytes = try readSharedPhoto(file.absoluteString)
            #else
            if file.isFileURL {
                let metadata = try file.resourceValues(forKeys: [.fileSizeKey])
                if let size = metadata.fileSize, size > 20_000_000 {
                    throw AppProblem(message: "Choose an image smaller than 20 MB.")
                }
            }
            let bytes = try Data(contentsOf: file, options: .mappedIfSafe)
            #endif
            guard bytes.count <= 20_000_000 else { throw AppProblem(message: "Choose an image smaller than 20 MB.") }
            #if os(iOS) && !SKIP
            let type = CGImageSourceCreateWithData(bytes as CFData, nil).flatMap { CGImageSourceGetType($0) }
            let mime = type.flatMap { UTType($0 as String)?.preferredMIMEType } ?? "application/octet-stream"
            #else
            let mime = "application/octet-stream"
            #endif
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"image\"; filename=\"photo\"\r\nContent-Type: \(mime)\r\n\r\n".utf8))
            body.append(bytes)
            body.append(Data("\r\n".utf8))
        }
        body.append(Data("--\(boundary)--\r\n".utf8))
        _ = try await request("/api/save", method: "POST", body: body, type: "multipart/form-data; boundary=\(boundary)")
    }
}
