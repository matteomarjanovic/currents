import Foundation

struct Actor: Decodable {
    let did: String
    let handle: String
    let avatar: String?
    let displayName: String?
    var youFollow: Bool? = nil
    var followUri: String? = nil
    var description: String? = nil
    var followersCount: Int? = nil
    var followsCount: Int? = nil
    var viewer: Relationship? = nil

    struct Relationship: Decodable {
        let following: String?
        var blocking: String? = nil
        var blockedBy: Bool? = nil
    }

    var pronouns: String? = nil
    var website: String? = nil
    var banner: String? = nil
}

struct ImageContent: Decodable {
    let blobCid: String?
    let imageUrl: String?
    let width: Int?
    let height: Int?
    var alt: String?
    let attribution: Attribution?
    var palette: [String]? = nil
    var dominantColor: String? = nil

    struct Attribution: Decodable {
        let credit: String?
        let license: String?
        var url: String? = nil
    }

    var aspect: Double {
        guard let width, let height, width > 0, height > 0 else { return 0.75 }
        return Double(width) / Double(height)
    }

    func url(width: Int) -> URL? {
        Self.url(imageUrl, width: width)
    }

    static func url(_ imageUrl: String?, width: Int) -> URL? {
        guard let imageUrl, var parts = URLComponents(string: imageUrl),
              parts.scheme == "https" else { return nil }
        if parts.host == "cdn.currents.is", parts.path.hasPrefix("/img/") {
            var items = parts.queryItems ?? []
            items.append(URLQueryItem(name: "optimizer", value: "image"))
            items.append(URLQueryItem(name: "width", value: String(width)))
            parts.queryItems = items
        }
        return parts.url
    }
}

struct Save: Decodable, Identifiable {
    let uri: String
    let author: Actor
    var content: ImageContent
    let text: String?
    let originUrl: String?
    var labels: [MediaLabel]?
    var viewer: Viewer?
    var createdAt: String? = nil
    var originAtprotoRef: RecordRef? = nil
    var resaveOf: RecordRef? = nil

    struct MediaLabel: Decodable { let val: String }
    struct Viewer: Decodable {
        let saves: [Membership]?
        var attribution: ImageContent.Attribution? = nil
    }
    struct RecordRef: Codable { let uri: String; let cid: String }
    struct Membership: Decodable {
        let collectionUri: String
        let saveUri: String
    }

    var id: String { uri }
    var description: String {
        if let alt = content.alt, !alt.isEmpty { return alt }
        return "Image saved by @\(author.handle)"
    }
}

struct FeedPage: Decodable {
    let feed: [Save]
    let cursor: String?
}

struct SavesPage: Decodable {
    let saves: [Save]
    let cursor: String?
    var collection: CollectionItem? = nil
}

struct CollectionItem: Decodable, Identifiable {
    let uri: String
    var name: String
    var parentUri: String?
    let saveCount: Int?
    var previews: [Preview]? = nil
    var sectionCount: Int? = nil
    var lastSavedAt: String? = nil
    var createdAt: String? = nil
    var viewer: Viewer? = nil
    var author: Actor? = nil
    var cid: String? = nil
    var description: String? = nil

    struct Viewer: Decodable {
        let pinned: Bool?
        var favourite: String? = nil
    }

    struct Preview: Decodable {
        let url: String
        let labels: [String]?
    }
    var id: String { uri }
}

struct CollectionsPage: Decodable {
    let collections: [CollectionItem]
    let cursor: String?
}

struct Moderation: Codable {
    var porn: String
    var sexual: String
    var nudity: String
    var graphicMedia: String
    var aiGenerated: String
    static let guest = Moderation(porn: "hide", sexual: "hide", nudity: "hide", graphicMedia: "hide", aiGenerated: "show")

    func visibility(_ save: Save) -> String {
        visibility(labels: save.labels?.map { $0.val } ?? [])
    }

    func visibility(labels: [String]) -> String {
        var result = "show"
        for label in labels {
            let level: String
            switch label {
            case "!hide": return "hide"
            case "porn": level = porn
            case "sexual": level = sexual
            case "nudity": level = nudity
            case "graphic-media": level = graphicMedia
            case "currents-ai-generated": level = aiGenerated
            default: continue
            }
            if level == "hide" { return "hide" }
            if level == "blur" { result = "blur" }
        }
        return result
    }
}

struct AppProblem: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

enum APIError: Error {
    case unauthorized
    case expiredCursor
    case scopeMissing
}
