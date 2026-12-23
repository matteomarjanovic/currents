import XCTest
@testable import Currents

final class CurrentsTests: XCTestCase {
    private func save(_ uri: String, _ width: Int, _ height: Int, _ labels: [String] = []) throws -> Save {
        let json: [String: Any] = [
            "uri": uri, "author": ["did": "did:plc:example", "handle": "test.example"],
            "content": ["width": width, "height": height, "imageUrl": "https://cdn.currents.is/img/did/cid"],
            "labels": labels.map { ["val": $0] }
        ]
        return try JSONDecoder().decode(Save.self, from: JSONSerialization.data(withJSONObject: json))
    }

    func testMasonryKeepsImageShapeAndFillsShortestColumn() throws {
        let cards = try [save("portrait", 100, 200), save("wide", 200, 100), save("square", 100, 100),
                         save("long", 100, 900), save("last", 100, 150)]
        let lanes = masonryColumns(cards, width: 386, count: 2)
        XCTAssertEqual(lanes.map { $0.map(\.uri) }, [["portrait", "last"], ["wide", "square", "long"]])
        XCTAssertEqual(try save("unknown", 0, 0).content.aspect, 0.75)
    }

    func testModerationUsesMostRestrictiveLabel() throws {
        let card = try save("item", 300, 400, ["nudity", "graphic-media"])
        XCTAssertEqual(Moderation.guest.visibility(card), "hide")
        var prefs = Moderation.guest
        prefs.nudity = "show"
        prefs.graphicMedia = "blur"
        XCTAssertEqual(prefs.visibility(card), "hide")
        prefs.graphicMedia = "show"
        XCTAssertEqual(prefs.visibility(card), "show")
        XCTAssertEqual(prefs.visibility(try save("item", 1, 1, ["!hide"])), "hide")
    }

    func testSensitiveContentRequiresShowForEachCategory() throws {
        let prefs = try JSONDecoder().decode(Moderation.self, from: Data(#"{"porn":"show","sexual":"show","nudity":"show","graphicMedia":"blur","aiGenerated":"hide"}"#.utf8))
        for label in ["porn", "sexual", "nudity", "graphic-media", "currents-nsfw-suspected", "currents-violence-suspected", "currents-ai-generated-suspected"] {
            XCTAssertEqual(Moderation.guest.visibility(labels: [label]), label == "currents-ai-generated-suspected" ? "show" : "hide")
        }
        XCTAssertEqual(prefs.visibility(labels: ["currents-nsfw-suspected"]), "show")
        XCTAssertEqual(prefs.visibility(labels: ["currents-violence-suspected"]), "hide")
        XCTAssertEqual(prefs.visibility(labels: ["currents-ai-generated-suspected"]), "hide")
        XCTAssertEqual(prefs.visibility(labels: ["!hide", "porn"]), "hide")
        let preview = try JSONDecoder().decode(CollectionItem.Preview.self, from: Data(#"{"url":"https://example.com/image","externalLabels":[{"val":"sexual"}]}"#.utf8))
        XCTAssertEqual(Moderation.guest.visibility(labels: preview.moderationLabels), "hide")
    }

    @MainActor func testEachTabKeepsItsNavigationStack() throws {
        let nav = MobileNavigation()
        let item = try save("one", 50, 80)
        nav.open(item, in: [item])
        let exploreKey = try XCTUnwrap(nav.path.first)
        nav.mode = .search
        XCTAssertTrue(nav.path.isEmpty)
        nav.open(item, in: [item])
        let searchKey = try XCTUnwrap(nav.path.first)
        nav.mode = .explore
        XCTAssertEqual(nav.path, [exploreKey])
        nav.setPath([], for: .search)
        XCTAssertNotNil(nav.runs[exploreKey])
        XCTAssertNil(nav.runs[searchKey])
    }

    func testCollectionPreviewsUseTheViewersModerationChoices() throws {
        let json = #"{"uri":"at://example","name":"Posters","saveCount":2,"previews":[{"url":"https://example.com/a","labels":["nudity"]},{"url":"https://example.com/b"}]}"#
        let item = try JSONDecoder().decode(CollectionItem.self, from: Data(json.utf8))
        let previews = try XCTUnwrap(item.previews)
        XCTAssertEqual(previews.count, 2)
        let visible = previews.filter { Moderation.guest.visibility(labels: $0.labels ?? []) != "hide" }
        XCTAssertEqual(visible.map(\.url), ["https://example.com/b"])
    }

    func testSheetPromotesSuggestionThenRememberedSectionAndParent() {
        func item(_ id: String, _ parent: String? = nil, pinned: Bool = false) -> CollectionItem {
            CollectionItem(uri: id, name: id, parentUri: parent, saveCount: 0, viewer: CollectionItem.Viewer(pinned: pinned))
        }
        let items = [item("a"), item("b"), item("pin", pinned: true), item("last", "a"), item("rec", "b")]
        XCTAssertEqual(orderedDestinations(items, parent: nil, last: "last", suggestion: "rec").map(\.uri), ["rec", "last", "a", "pin", "b"])
        XCTAssertEqual(orderedDestinations(items, parent: nil, last: "last", suggestion: "last").map(\.uri), ["last", "a", "pin", "b"])
        XCTAssertEqual(orderedDestinations(items, parent: "a", last: "last", suggestion: "rec").map(\.uri), ["last"])
        XCTAssertEqual(orderedDestinations(items, parent: nil, last: "last", suggestion: "rec", matching: " AS ").map(\.uri), ["last"])
        XCTAssertTrue(orderedDestinations(items, parent: "b", last: "last", suggestion: nil, matching: "last").isEmpty)
    }

    @MainActor func testSheetReopensWithSuccessfulSavesDuringIndexing() throws {
        let nav = MobileNavigation()
        let item = try save("one", 10, 10)
        XCTAssertTrue(nav.destinations(for: item).isEmpty)
        nav.didSave(item, membership: Save.Membership(collectionUri: "", saveUri: "profile-save"), viewer: nil)
        nav.refreshDestinations(item)
        nav.didSave(item, membership: Save.Membership(collectionUri: "section", saveUri: "section-save"), viewer: nil)
        XCTAssertEqual(nav.destinations(for: item), Set(["", "section"]))
    }

    @MainActor func testRemovingSaveDoesNotReappearDuringIndexing() throws {
        let payload = #"{"uri":"original","author":{"did":"did:example:user","handle":"example.com"},"content":{"blobCid":"blob"},"viewer":{"saves":[{"collectionUri":"collection","saveUri":"old-save"},{"collectionUri":"","saveUri":"profile-save"}]}}"#
        let save = try JSONDecoder().decode(Save.self, from: Data(payload.utf8))
        let nav = MobileNavigation()
        nav.didRemove(saveURI: "old-save")
        nav.refreshDestinations(save)
        XCTAssertEqual(nav.destinations(for: save), Set([""]))
        nav.didSave(save, membership: Save.Membership(collectionUri: "collection", saveUri: "new-save"), viewer: nil)
        nav.refreshDestinations(save)
        XCTAssertEqual(nav.memberships(for: save).map(\.saveUri), ["profile-save", "new-save"])
    }

    func testCallbackAndSearchEncoding() throws {
        XCTAssertEqual(try CurrentsAPI.callbackToken(URL(string: "currents://oauth-callback?token=abc")!, scheme: "currents"), "abc")
        for raw in ["currents://oauth-callback/extra?token=a", "other://oauth-callback?token=a",
                    "currents://oauth-callback?token=a&token=b", "currents://user@oauth-callback?token=a"] {
            XCTAssertThrowsError(try CurrentsAPI.callbackToken(URL(string: raw)!, scheme: "currents"))
        }
        let url = CurrentsAPI.address("/xrpc/search", [URLQueryItem(name: "q", value: "A+B & C")])
        XCTAssertTrue(url.absoluteString.contains("A%2BB%20%26%20C"))
    }
}
