import XCTest

final class ExploreTests: XCTestCase {
    @MainActor func testBrowseLiveFeedAndInlineRelated() throws {
        let app = XCUIApplication()
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        guard tile.waitForExistence(timeout: 30) else { throw XCTSkip("The public Explore feed is unavailable.") }
        XCTAssertTrue(app.buttons["Search"].exists)
        XCTAssertTrue(app.buttons["Adjust personalization"].exists)
        let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            self.hasLoadedPhoto(tile.screenshot().image)
        }, object: nil)
        XCTAssertEqual(XCTWaiter.wait(for: [ready], timeout: 15), .completed)
        snapshot("Explore")
        tile.tap()
        XCTAssertTrue(app.buttons["Go back"].waitForExistence(timeout: 10))
        let firstBack = app.buttons["Go back"].identifier
        XCTAssertTrue(app.buttons["Image actions"].exists)
        snapshot("Detail")
        for _ in 0..<4 where !app.staticTexts["Related"].isHittable { app.swipeUp() }
        XCTAssertTrue(app.staticTexts["Related"].isHittable)
        let related = app.buttons.matching(identifier: "saveTile").firstMatch
        XCTAssertTrue(related.waitForExistence(timeout: 15))
        snapshot("Related")
        related.tap()
        let nestedBack = app.buttons.matching(NSPredicate(format: "label == %@ AND identifier != %@", "Go back", firstBack)).firstMatch
        XCTAssertTrue(nestedBack.waitForExistence(timeout: 8))
        nestedBack.tap()
        let back = app.buttons[firstBack]
        XCTAssertTrue(back.waitForExistence(timeout: 8))
        XCTAssertTrue(back.isHittable)
        back.tap()
        XCTAssertTrue(app.buttons["Search"].waitForExistence(timeout: 10))
        app.buttons["Search"].tap()
        XCTAssertTrue(app.textFields["Search…"].waitForExistence(timeout: 5))
    }

    @MainActor func testLongPressOpensQuickActionsAboveTheGrid() throws {
        let app = XCUIApplication()
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        guard tile.waitForExistence(timeout: 30) else { throw XCTSkip("The public Explore feed is unavailable.") }
        tile.press(forDuration: 0.8)
        XCTAssertTrue(app.staticTexts["Quick actions"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Copy link"].exists)
        XCTAssertTrue(app.buttons["Save somewhere else"].exists)
        app.swipeDown()
        XCTAssertTrue(app.buttons["Search"].waitForExistence(timeout: 8))
    }

    private func hasLoadedPhoto(_ image: UIImage) -> Bool {
        guard let cg = image.cgImage else { return false }
        var pixels = [UInt8](repeating: 0, count: 32 * 32 * 4)
        guard let context = CGContext(data: &pixels, width: 32, height: 32, bitsPerComponent: 8, bytesPerRow: 128,
                                      space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return false }
        context.draw(cg, in: CGRect(x: 0, y: 0, width: 32, height: 32))
        let shades = stride(from: 0, to: pixels.count, by: 4).map { pixels[$0] / 8 }
        return Set(shades).count > 8
    }

    private func snapshot(_ name: String) {
        let image = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        image.name = name
        image.lifetime = .keepAlways
        add(image)
    }
}
