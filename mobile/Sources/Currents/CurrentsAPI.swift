import Foundation

struct CurrentsAPI {
    let token: String?

    static func address(_ path: String, _ query: [URLQueryItem] = []) -> URL {
        var parts = URLComponents(string: "https://currents.is")!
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
        #if os(iOS) && DEBUG && targetEnvironment(simulator)
        if LibraryTestFixture.enabled { config.protocolClasses = [LibraryTestFixture.self] }
        #endif
        config.httpShouldSetCookies = false
        config.timeoutIntervalForRequest = 30
        return URLSession(configuration: config)
    }()

    func request(_ path: String, query: [URLQueryItem] = [], method: String = "GET",
                 body: Data? = nil, type: String? = nil) async throws -> Data {
        var req = URLRequest(url: Self.address(path, query))
        req.httpMethod = method
        req.httpBody = body
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let type { req.setValue(type, forHTTPHeaderField: "Content-Type") }
        let (data, response) = try await Self.session.data(for: req)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            if status == 401 { throw APIError.unauthorized }
            if status == 400, let fault = try? JSONDecoder().decode([String: String].self, from: data),
               fault["error"] == "ExpiredCursor" { throw APIError.expiredCursor }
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

    func me() async throws -> Actor {
        let data = try await request("/api/me")
        return try JSONDecoder().decode(Actor.self, from: data)
    }

    func moderation() async throws -> Moderation {
        let data = try await request("/api/moderation/prefs")
        return try JSONDecoder().decode(Moderation.self, from: data)
    }

    func collections(_ did: String) async throws -> [CollectionItem] {
        var result: [CollectionItem] = []
        var cursor: String?
        repeat {
            var query = [URLQueryItem(name: "actor", value: did), URLQueryItem(name: "limit", value: "100")]
            if let cursor { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let data = try await request("/xrpc/is.currents.feed.getActorCollections", query: query)
            let page = try JSONDecoder().decode(CollectionsPage.self, from: data)
            result.append(contentsOf: page.collections)
            cursor = page.cursor
        } while cursor != nil && cursor != ""
        return result
    }

    func page(_ endpoint: String, query: [URLQueryItem], cursor: String?, limit: Int = 50) async throws -> SavesPage {
        var items = query
        items.append(URLQueryItem(name: "limit", value: String(limit)))
        if let cursor { items.append(URLQueryItem(name: "cursor", value: cursor)) }
        let data = try await request("/xrpc/is.currents.feed." + endpoint, query: items)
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
        let prefix = "at://\(viewerDID)/is.currents.feed.save/"
        guard saveURI.hasPrefix(prefix) else { throw AppProblem(message: "This save does not belong to your account.") }
        let key = String(saveURI.dropFirst(prefix.count))
        guard !key.isEmpty, key != ".", key != ".." else { throw AppProblem(message: "Could not identify this save.") }
        for character in key where !"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._~:-".contains(character) {
            throw AppProblem(message: "Could not identify this save.")
        }
        _ = try await request("/api/save/" + key, method: "DELETE")
    }

    func createCollection(_ name: String, parent: String) async throws -> CollectionItem {
        var form = URLComponents()
        form.queryItems = [URLQueryItem(name: "name", value: name), URLQueryItem(name: "parent", value: parent)]
        let encoded = (form.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
        let data = try await request("/api/collection", method: "POST", body: Data(encoded.utf8),
                                     type: "application/x-www-form-urlencoded")
        let record = try JSONDecoder().decode([String: String].self, from: data)
        guard let uri = record["uri"] else { throw AppProblem(message: "Could not read the new collection.") }
        return CollectionItem(uri: uri, name: name, parentUri: parent.isEmpty ? nil : parent, saveCount: 0)
    }

    func upload(file: URL?, remote: String, alt: String, note: String, destination: String, origin: String = "") async throws {
        let boundary = UUID().uuidString
        var body = Data()
        let fields = ["collection": destination, "alt": alt, "title": note, "imageUrl": remote, "url": origin]
        for (key, value) in fields {
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(key)\"\r\n\r\n\(value)\r\n".utf8))
        }
        if let file {
            #if SKIP
            let bytes = try readSharedPhoto(file.absoluteString)
            #else
            if file.isFileURL {
                let attrs = try FileManager.default.attributesOfItem(atPath: file.path)
                if let size = attrs[.size] as? NSNumber, size.intValue > 20_000_000 {
                    throw AppProblem(message: "Choose an image smaller than 20 MB.")
                }
            }
            let bytes = try Data(contentsOf: file, options: .mappedIfSafe)
            #endif
            guard bytes.count <= 20_000_000 else { throw AppProblem(message: "Choose an image smaller than 20 MB.") }
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"image\"; filename=\"photo\"\r\nContent-Type: application/octet-stream\r\n\r\n".utf8))
            body.append(bytes)
            body.append(Data("\r\n".utf8))
        }
        body.append(Data("--\(boundary)--\r\n".utf8))
        _ = try await request("/api/save", method: "POST", body: body, type: "multipart/form-data; boundary=\(boundary)")
    }
}
