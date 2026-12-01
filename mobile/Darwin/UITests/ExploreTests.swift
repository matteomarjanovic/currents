import XCTest

final class ExploreTests: XCTestCase {
    @MainActor func testBrowseLiveFeedAndInlineRelated() throws {
        let app = XCUIApplication()
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        guard tile.waitForExistence(timeout: 30) else { throw XCTSkip("The public Explore feed is unavailable.") }
        XCTAssertTrue(app.buttons["Search"].exists)
        XCTAssertTrue(app.staticTexts["feedSelection"].exists)
        let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            self.hasLoadedPhoto(tile.screenshot().image)
        }, object: nil)
        XCTAssertEqual(XCTWaiter.wait(for: [ready], timeout: 15), .completed)
        snapshot("Explore")
        tile.tap()
        let history = app.buttons["Image history"]
        XCTAssertTrue(history.waitForExistence(timeout: 10))
        let firstHistory = history.identifier
        XCTAssertTrue(app.buttons["Image actions"].exists)
        snapshot("Detail")
        for _ in 0..<4 where !app.staticTexts["Related"].isHittable { app.swipeUp() }
        XCTAssertTrue(app.staticTexts["Related"].isHittable)
        let related = app.buttons.matching(identifier: "saveTile").firstMatch
        XCTAssertTrue(related.waitForExistence(timeout: 15))
        snapshot("Related")
        related.tap()
        let nestedHistory = app.buttons.matching(NSPredicate(format: "label == %@ AND identifier != %@", "Image history", firstHistory)).firstMatch
        XCTAssertTrue(nestedHistory.waitForExistence(timeout: 8))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.buttons[firstHistory].waitForExistence(timeout: 8))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.staticTexts["feedSelection"].waitForExistence(timeout: 8))
        tab("Search", in: app).tap()
        XCTAssertTrue(app.searchFields.firstMatch.waitForExistence(timeout: 5))
    }

    @MainActor func testLongPressOpensQuickActionsAboveTheGrid() throws {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        XCTAssertTrue(tile.waitForExistence(timeout: 20))
        tile.press(forDuration: 0.7)
        let title = app.navigationBars["Quick actions"]
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        if UIDevice.current.userInterfaceIdiom == .phone { XCTAssertGreaterThan(title.frame.minY, app.frame.height * 0.35) }
        let create = app.buttons["New collection"]
        XCTAssertTrue(create.exists)
        let profile = app.buttons.matching(NSPredicate(format: "label == %@ AND value CONTAINS %@", "Profile", "Unsorted")).firstMatch
        let recommended = app.buttons["Typography"]
        XCTAssertTrue(recommended.waitForExistence(timeout: 5))
        XCTAssertLessThan(profile.frame.minY, recommended.frame.minY)
        snapshot("Save sheet")
        if UIDevice.current.userInterfaceIdiom == .phone {
            let y = create.frame.midY / app.frame.height
            let right = app.coordinate(withNormalizedOffset: CGVector(dx: 0.84, dy: y))
            let left = app.coordinate(withNormalizedOffset: CGVector(dx: 0.16, dy: y))
            right.press(forDuration: 0.1, thenDragTo: left)
            XCTAssertTrue(app.buttons["Report"].isHittable)
            left.press(forDuration: 0.1, thenDragTo: right)
            XCTAssertTrue(create.isHittable)
        }
        recommended.tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 5))

        tile.press(forDuration: 0.7)
        XCTAssertTrue(recommended.waitForExistence(timeout: 5))
        XCTAssertTrue(recommended.isEnabled)
        XCTAssertTrue((recommended.value as? String)?.contains("saved") == true)
        recommended.tap()
        let confirmation = app.alerts["This image is only saved in this collection"]
        XCTAssertTrue(confirmation.waitForExistence(timeout: 5))
        confirmation.buttons["Cancel"].tap()
        XCTAssertTrue((recommended.value as? String)?.contains("saved") == true)
        if UIDevice.current.userInterfaceIdiom == .phone {
            app.swipeUp()
            XCTAssertLessThan(title.frame.minY, app.frame.height * 0.35)
        }
        app.buttons["Architecture"].tap()
        XCTAssertTrue(app.buttons["Whole collection"].waitForExistence(timeout: 5))
        app.buttons["Interiors"].tap()
        XCTAssertTrue(app.buttons["Whole collection"].exists)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        recommended.tap()
        let removed = XCTNSPredicateExpectation(
            predicate: NSPredicate(format: "NOT value CONTAINS %@", "saved"), object: recommended)
        XCTAssertEqual(XCTWaiter.wait(for: [removed], timeout: 5), .completed)
        XCTAssertTrue(title.exists)
        profile.tap()
        XCTAssertTrue(title.exists)
        create.tap()
        XCTAssertTrue(app.textFields["Collection name"].waitForExistence(timeout: 5))
        app.buttons["newCollectionParent"].tap()
        app.buttons["Architecture"].tap()
        app.textFields["Collection name"].tap()
        app.textFields["Collection name"].typeText("Study")
        app.buttons["Create and save"].tap()
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        let created = app.buttons["Architecture / Study"]
        XCTAssertTrue(created.waitForExistence(timeout: 5))
        XCTAssertTrue(created.isEnabled)
        XCTAssertTrue((created.value as? String)?.contains("saved") == true)
        app.buttons["Done"].tap()
        XCTAssertTrue(tile.waitForExistence(timeout: 5))
    }

    @MainActor func testNavbarDestinationsAndPageActions() {
        let app = XCUIApplication()
        app.launch()
        let tabs = app.tabBars.firstMatch
        let profile = tab("Profile", in: app)
        let explore = tab("Explore", in: app)
        let organize = tab("Organize", in: app)
        let search = tab("Search", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        XCTAssertFalse(tabs.buttons["Add"].exists)
        let selector = app.staticTexts["feedSelection"]
        XCTAssertEqual(selector.frame.midX, app.frame.midX, accuracy: 4)
        XCTAssertFalse(app.buttons["Go to home"].exists)
        XCTAssertTrue(app.buttons["Previous feed"].exists)
        XCTAssertTrue(app.buttons["Next feed"].exists)

        // Scrub the selected tab to its neighbor using the system tab bar.
        if UIDevice.current.userInterfaceIdiom == .phone {
            explore.press(forDuration: 0.3, thenDragTo: organize)
            XCTAssertTrue(organize.isSelected)
        }
        profile.tap()
        XCTAssertTrue(app.buttons["Notifications"].exists)
        XCTAssertTrue(app.buttons["Settings"].exists)
        app.buttons["More profile options"].tap()
        XCTAssertTrue(app.buttons["Blog"].waitForExistence(timeout: 5))
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.15, dy: 0.7)).tap()

        search.tap()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 8))
        field.tap()
        field.typeText("ocean")
        XCTAssertTrue(app.buttons["Search images for “ocean”"].waitForExistence(timeout: 5))
        app.buttons["Search collections for “ocean”"].tap()
        XCTAssertEqual(app.sheets.count, 0)
        // The search-role tab folds the other destinations into a return control.
        if !explore.exists {
            tabs.buttons.matching(NSPredicate(format: "value == %@", "Collapsed")).firstMatch.tap()
        }
        explore.tap()
        XCTAssertTrue(selector.waitForExistence(timeout: 5))
        search.tap()
        field.tap()
        XCTAssertEqual(field.value as? String, "ocean")
        app.buttons["Search by color"].tap()
        XCTAssertTrue(app.textFields["Hex color"].exists || app.buttons["Log in to search by color"].exists)
    }

    @MainActor func testExploreSelectorTracksScrollDirection() throws {
        let app = XCUIApplication()
        app.launch()
        let selector = app.staticTexts["feedSelection"]
        XCTAssertTrue(selector.waitForExistence(timeout: 20))
        guard app.buttons["saveTile"].firstMatch.waitForExistence(timeout: 25) else { throw XCTSkip("Public feed unavailable") }
        app.swipeUp()
        XCTAssertTrue(selector.waitForNonExistence(timeout: 4))
        app.swipeDown()
        XCTAssertTrue(selector.waitForExistence(timeout: 4))
    }

    @MainActor func testSwipeBetweenExploreFeeds() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let feed = app.staticTexts["feedSelection"]
        XCTAssertTrue(feed.waitForExistence(timeout: 20))
        let general = app.buttons.matching(NSPredicate(format: "label == %@", "General poster")).firstMatch
        XCTAssertTrue(general.waitForExistence(timeout: 10))
        XCTAssertEqual(feed.value as? String, "General")

        app.swipeLeft()
        let newWorlds = app.buttons.matching(NSPredicate(format: "label == %@", "New worlds poster")).firstMatch
        XCTAssertTrue(newWorlds.waitForExistence(timeout: 10))
        XCTAssertEqual(feed.value as? String, "New worlds")
        XCTAssertFalse(app.buttons["Next feed"].isEnabled)

        app.buttons["Previous feed"].tap()
        XCTAssertEqual(feed.value as? String, "General")
        if UIDevice.current.userInterfaceIdiom == .phone {
            feed.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.5))
                .press(forDuration: 0.05, thenDragTo: feed.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.5)))
        } else {
            app.swipeRight()
        }
        let personal = app.buttons.matching(NSPredicate(format: "label == %@", "Personal poster")).firstMatch
        XCTAssertTrue(personal.waitForExistence(timeout: 10))
        XCTAssertEqual(feed.value as? String, "Personal")
        XCTAssertFalse(app.buttons["Previous feed"].isEnabled)
    }

    @MainActor func testProfileCoversAndAdaptiveOrganize() throws {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        let cover = app.buttons.matching(identifier: "collectionCover").firstMatch
        XCTAssertTrue(cover.waitForExistence(timeout: 12))
        snapshot("Profile collections")
        cover.tap()
        XCTAssertTrue(app.navigationBars.buttons.element(boundBy: 0).waitForExistence(timeout: 5))
        tab("Organize", in: app).tap()
        let all = app.buttons["All saves"]
        XCTAssertTrue(all.waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Add"].exists)
        snapshot("Organize browser")
        all.tap()
        XCTAssertTrue(app.navigationBars["All saves"].waitForExistence(timeout: 8))
        XCTAssertEqual(app.sheets.count, 0)
        snapshot("Organize content")
        if UIDevice.current.userInterfaceIdiom == .phone {
            app.navigationBars.buttons.element(boundBy: 0).tap()
            XCTAssertTrue(all.waitForExistence(timeout: 8))
        } else { XCTAssertTrue(all.isHittable) }
        profile.tap()
        XCTAssertFalse(cover.isHittable)
    }

    @MainActor private func tab(_ label: String, in app: XCUIApplication) -> XCUIElement {
        // iPadOS exposes its top tab strip as toolbar buttons.
        let buttons = UIDevice.current.userInterfaceIdiom == .pad ? app.buttons : app.tabBars.buttons
        return buttons.matching(NSPredicate(format: "label == %@", label)).firstMatch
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
