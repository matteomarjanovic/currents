import Foundation

struct PinterestBoard: Decodable, Identifiable {
    let id: String
    let name: String
    let pinCount: Int
    let url: String
}

struct PinterestSection: Decodable {
    let id: String
    let title: String
    let url: String
}

struct PinterestBoards: Decodable {
    let username: String
    let boards: [PinterestBoard]?
}

struct PinterestImportSession: Decodable, Identifiable {
    let sessionId: String
    let username: String
    let startedAt: String
    var active: Bool? = nil
    var id: String { sessionId }
}

struct PinterestImportJob: Decodable, Identifiable {
    let jobId: String
    let boardName: String
    let status: String
    let phase: String
    let queued: Int
    let running: Int
    let done: Int
    let failed: Int
    let listed: Int?
    let missing: Int
    let unsupported: Int
    let canRetry: Bool
    let listingIncomplete: Bool
    let outcome: String

    var id: String { jobId }
    var active: Bool { status == "listing" || status == "running" }
    var completed: Bool { outcome == "complete" && listed != nil }
    var total: Int { queued + running + done + failed }
}

struct PinterestImportTarget {
    let board: PinterestBoard
    let section: PinterestSection?
    let filterSectionPins: Bool

    var key: String { board.id + ":" + (section?.id ?? "") }
    var rootKey: String { board.id + ":" }
    var name: String { section?.title ?? board.name }
    var sourceURL: String { section?.url ?? board.url }
}

struct PinterestImportRetry: Decodable {
    let retried: Int
    let skipped: Int
}

extension CurrentsAPI {
    private struct SectionsResponse: Decodable { let sections: [PinterestSection]? }
    private struct SessionsResponse: Decodable { let sessions: [PinterestImportSession] }
    private struct JobsResponse: Decodable { let jobs: [PinterestImportJob] }
    private struct JobRequest: Encodable {
        let importSessionId: String
        let pinterestBoardId: String
        let pinterestBoardName: String
        let pinterestBoardUrl: String
        let pinterestSectionId: String?
        let filterSectionPins: Bool
        let pinterestPinCount: Int
        let pinterestUsername: String
        let collectionUri: String
    }

    func pinterestBoards(_ input: String) async throws -> PinterestBoards {
        let data = try await request("/api/import/pinterest/boards",
                                     query: [URLQueryItem(name: "username", value: input)])
        return try JSONDecoder().decode(PinterestBoards.self, from: data)
    }

    func pinterestSections(_ board: PinterestBoard) async throws -> [PinterestSection] {
        let data = try await request("/api/import/pinterest/sections", query: [
            URLQueryItem(name: "boardId", value: board.id), URLQueryItem(name: "boardUrl", value: board.url)
        ])
        return try JSONDecoder().decode(SectionsResponse.self, from: data).sections ?? []
    }

    func importSessions() async throws -> [PinterestImportSession] {
        let data = try await request("/api/import/sessions", reload: true)
        return try JSONDecoder().decode(SessionsResponse.self, from: data).sessions
    }

    func importJobs(_ sessionID: String) async throws -> [PinterestImportJob] {
        let data = try await request("/api/import/sessions/" + sessionID, reload: true)
        return try JSONDecoder().decode(JobsResponse.self, from: data).jobs
    }

    func queuePinterestImport(_ target: PinterestImportTarget, session: PinterestImportSession, destination: String) async throws {
        let boardName = target.section.map { target.board.name + " › " + $0.title } ?? target.board.name
        let payload = JobRequest(importSessionId: session.id, pinterestBoardId: target.board.id,
                                 pinterestBoardName: boardName, pinterestBoardUrl: target.sourceURL,
                                 pinterestSectionId: target.section?.id, filterSectionPins: target.filterSectionPins,
                                 pinterestPinCount: target.board.pinCount, pinterestUsername: session.username,
                                 collectionUri: destination)
        let body = try JSONEncoder().encode(payload)
        _ = try await request("/api/import/pinterest/jobs", method: "POST", body: body, type: "application/json")
    }

    func retryImport(_ sessionID: String) async throws -> PinterestImportRetry {
        let data = try await request("/api/import/sessions/" + sessionID + "/retry", method: "POST",
                                     body: Data("{}".utf8), type: "application/json")
        return try JSONDecoder().decode(PinterestImportRetry.self, from: data)
    }
}
