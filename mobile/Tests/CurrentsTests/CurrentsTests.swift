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
        XCTAssertEqual(prefs.visibility(card), "blur")
        XCTAssertEqual(prefs.visibility(try save("item", 1, 1, ["!hide"])), "hide")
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
