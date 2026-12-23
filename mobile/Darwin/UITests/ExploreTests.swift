import XCTest
import StoreKitTest

final class ExploreTests: XCTestCase {
    @MainActor func testBrowseLiveFeedAndInlineRelated() throws {
        let app = XCUIApplication()
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        guard tile.waitForExistence(timeout: 30) else { throw XCTSkip("Live Explore requires a signed-in session and a reachable feed.") }
        XCTAssertTrue(app.buttons["Search"].exists)
        XCTAssertTrue(app.segmentedControls["feedTabs"].exists)
        let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in
            self.hasLoadedPhoto(tile.screenshot().image)
        }, object: nil)
        XCTAssertEqual(XCTWaiter.wait(for: [ready], timeout: 15), .completed)
        snapshot("Explore")
        tile.tap()
        let actions = app.buttons["Image actions"]
        XCTAssertTrue(actions.waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Image history"].exists)
        snapshot("Detail")
        for _ in 0..<4 where !app.staticTexts["Related"].isHittable { app.swipeUp() }
        XCTAssertTrue(app.staticTexts["Related"].isHittable)
        let related = app.buttons.matching(identifier: "saveTile").firstMatch
        XCTAssertTrue(related.waitForExistence(timeout: 15))
        snapshot("Related")
        related.tap()
        XCTAssertTrue(actions.waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Image history"].exists)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(related.waitForExistence(timeout: 8))
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.segmentedControls["feedTabs"].waitForExistence(timeout: 8))
        tab("Search", in: app).tap()
        XCTAssertTrue(app.searchFields.firstMatch.waitForExistence(timeout: 5))
    }

    @MainActor func testSlowSwipeFromQuickActionsCollection() {
        checkSlowSaveSheetSwipe(from: "Typography", detail: false)
    }

    @MainActor func testSlowSwipeFromQuickActionsButton() {
        checkSlowSaveSheetSwipe(from: "New collection", detail: false)
    }

    @MainActor func testSlowSwipeFromSaveDestination() {
        checkSlowSaveSheetSwipe(from: "Typography", detail: true)
    }

    @MainActor private func checkSlowSaveSheetSwipe(from label: String, detail: Bool) {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        XCTAssertTrue(tile.waitForExistence(timeout: 20))
        if detail {
            tile.tap()
            let save = app.buttons["Save"]
            XCTAssertTrue(save.waitForExistence(timeout: 8))
            save.tap()
        } else {
            tile.press(forDuration: 0.7)
        }
        let title = app.navigationBars[detail ? "Save to" : "Quick actions"]
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        let initialY = title.frame.minY
        let button = app.buttons[label]
        XCTAssertTrue(button.waitForExistence(timeout: 8))
        let start = button.coordinate(withNormalizedOffset: .init(dx: 0.5, dy: 0.5))
        start.press(forDuration: 0.65, thenDragTo: start.withOffset(.init(dx: 0, dy: -300)),
                    withVelocity: XCUIGestureVelocity(rawValue: 125), thenHoldForDuration: 0)
        XCTAssertTrue(title.exists)
        XCTAssertLessThan(title.frame.minY, initialY - 100)
        XCTAssertTrue(button.isEnabled)
        XCTAssertFalse((app.buttons["Typography"].value as? String)?.contains("saved") == true)
        button.tap()
        if label == "New collection" {
            XCTAssertTrue(app.navigationBars["New collection"].waitForExistence(timeout: 5))
        } else {
            XCTAssertTrue(title.waitForNonExistence(timeout: 5))
            XCTAssertTrue(app.staticTexts["Image saved"].waitForExistence(timeout: 5))
            if detail { XCTAssertTrue(app.buttons["Saved"].exists) }
        }
    }

    @MainActor func testSaveFiltersSections() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        XCTAssertTrue(tile.waitForExistence(timeout: 20))
        tile.press(forDuration: 0.7)
        XCTAssertTrue(app.buttons["Typography"].waitForExistence(timeout: 6))
        app.swipeUp()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        field.tap()
        field.typeText("Room")
        XCTAssertTrue(app.buttons["Architecture / Room 1"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Typography"].exists)
        snapshot("Save section matches")
    }

    @MainActor func testLongPressOpensQuickActionsAboveTheGrid() throws {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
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
        XCTAssertTrue(app.staticTexts["Save in…"].isHittable)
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
        let creation = app.navigationBars["New collection"]
        XCTAssertTrue(creation.exists)
        if UIDevice.current.userInterfaceIdiom == .phone {
            XCTAssertGreaterThan(creation.frame.minY, app.frame.height * 0.35)
        }
        XCTAssertFalse(app.buttons["newCollectionParent"].exists)
        XCTAssertTrue(app.descendants(matching: .any)["Collection description"].firstMatch.exists)
        app.textFields["Collection name"].tap()
        app.textFields["Collection name"].typeText("Study")
        creation.buttons["Create"].tap()
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        let created = app.buttons["Study"]
        XCTAssertTrue(created.waitForExistence(timeout: 5))
        XCTAssertTrue(created.isEnabled)
        XCTAssertTrue((created.value as? String)?.contains("saved") == true)
        app.buttons["Done"].tap()
        XCTAssertTrue(tile.waitForExistence(timeout: 5))
    }

    @MainActor func testNavbarDestinationsAndPageActions() {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let tabs = app.tabBars.firstMatch
        let profile = tab("Profile", in: app)
        let explore = tab("Explore", in: app)
        let organize = tab("Organize", in: app)
        let search = tab("Search", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        XCTAssertFalse(tabs.buttons["Add"].exists)
        let selector = app.segmentedControls["feedTabs"]
        XCTAssertEqual(selector.frame.midX, app.frame.midX, accuracy: 4)
        XCTAssertFalse(app.buttons["Go to home"].exists)
        snapshot("Explore feeds")
        for name in ["For you", "Discover", "Collection"] { XCTAssertTrue(selector.buttons[name].exists) }
        selector.buttons["Discover"].tap()
        XCTAssertTrue(selector.buttons["Discover"].isSelected)

        XCTAssertLessThan(explore.frame.midX, organize.frame.midX)
        XCTAssertLessThan(organize.frame.midX, profile.frame.midX)
        XCTAssertLessThan(profile.frame.midX, search.frame.midX)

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
        let showSearch = app.navigationBars["Search"].buttons["Search"]
        if showSearch.isHittable { showSearch.tap() }
        XCTAssertTrue(field.waitForExistence(timeout: 8))
        field.tap()
        XCTAssertTrue(app.buttons["woodland"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["Edit search scope"].exists)
        field.typeText("ocean")
        XCTAssertTrue(app.buttons["ocean waves"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["woodland"].exists)
        XCTAssertTrue(app.buttons["Ocean photography"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Casey")).firstMatch.exists)
        snapshot("Search suggestions")
        app.keyboards.buttons["Search"].tap()
        let scopes = app.segmentedControls.containing(.button, identifier: "Users").firstMatch
        XCTAssertTrue(scopes.buttons["Images"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Ocean result"].waitForExistence(timeout: 8))
        let palette = app.buttons["Search by color"]
        XCTAssertTrue(palette.isHittable)
        XCTAssertLessThan(field.frame.maxY, scopes.frame.minY)
        snapshot("Search scope bar")
        scopes.buttons["Collections"].tap()
        XCTAssertTrue(scopes.buttons["Collections"].isSelected)
        scopes.buttons["Users"].tap()
        XCTAssertTrue(scopes.buttons["Users"].isSelected)
        scopes.buttons["Images"].tap()
        XCTAssertEqual(app.sheets.count, 0)
        app.buttons["Search by color"].tap()
        XCTAssertTrue(app.textFields["Hex color"].waitForExistence(timeout: 8))
        app.buttons["Apply"].tap()
        XCTAssertTrue(app.buttons["Blue ocean result"].waitForExistence(timeout: 8))
        XCTAssertEqual(palette.value as? String, "#0284c7")
        snapshot("Search color token")
        XCTAssertFalse(app.buttons["Edit search scope"].exists)
    }

    @MainActor func testSearchScopesRemainVisibleAfterReopening() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let search = tab("Search", in: app)
        XCTAssertTrue(search.waitForExistence(timeout: 20))
        search.tap()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 8))
        field.tap()
        field.typeText("ocean")
        let scopes = app.segmentedControls.containing(.button, identifier: "Users").firstMatch
        XCTAssertTrue(scopes.isHittable)
        let close = app.buttons["Close"]
        if close.isHittable { close.tap() }
        tab("Explore", in: app).tap()
        search.tap()
        XCTAssertTrue(field.waitForExistence(timeout: 8))
        field.tap()
        XCTAssertTrue(scopes.isHittable)
        XCTAssertTrue(scopes.buttons["Users"].isHittable)
    }

    @MainActor func testSearchKeepsTabBarAfterSubmitting() {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let search = tab("Search", in: app)
        XCTAssertTrue(search.waitForExistence(timeout: 20))
        search.tap()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 8))
        snapshot("Search landing")
        field.tap()
        field.typeText("ocean")
        let keyboardSearch = app.keyboards.buttons["Search"]
        XCTAssertTrue(keyboardSearch.waitForExistence(timeout: 8))
        keyboardSearch.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 8))
        let palette = app.buttons["Search by color"]
        XCTAssertTrue(palette.isHittable)
        XCTAssertTrue(search.isHittable)
        XCTAssertTrue(tab("Explore", in: app).isHittable)
        let scopes = app.segmentedControls.containing(.button, identifier: "Users").firstMatch
        XCTAssertFalse(app.buttons["Edit search scope"].exists)
        XCTAssertTrue(scopes.buttons["Images"].isHittable)
        XCTAssertGreaterThan(palette.frame.midX, field.frame.midX)
        XCTAssertLessThanOrEqual(palette.frame.maxY, field.frame.minY)
        XCTAssertLessThan(field.frame.minY - palette.frame.maxY, 20)
        snapshot("Search actions with keyboard dismissed")
    }

    @MainActor func testRecentColorAndDirectoryLinks() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let search = tab("Search", in: app)
        XCTAssertTrue(search.waitForExistence(timeout: 20))
        search.tap()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(app.buttons["#df7653"].waitForExistence(timeout: 8))
        snapshot("Color history")
        field.tap()
        field.typeText("cas")
        let all = app.buttons["See all collections"]
        XCTAssertTrue(all.waitForExistence(timeout: 8))
        snapshot("Directory suggestions")
        all.tap()
        XCTAssertTrue(app.buttons["Cassette covers"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.segmentedControls.buttons["Collections"].isSelected)
        field.tap()
        field.buttons.firstMatch.tap()
        field.typeText("cas")
        let people = app.buttons["See all users"]
        XCTAssertTrue(people.waitForExistence(timeout: 8))
        people.tap()
        XCTAssertTrue(app.segmentedControls.buttons["Users"].isSelected)
        field.tap()
        field.buttons.firstMatch.tap()
        let hybrid = app.buttons["ocean, #0284c7"]
        XCTAssertTrue(hybrid.waitForExistence(timeout: 8))
        hybrid.tap()
        XCTAssertTrue(app.buttons["Blue ocean result"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5))
        snapshot("Restored color")
    }

    @MainActor func testColorOnlyHistory() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let search = tab("Search", in: app)
        XCTAssertTrue(search.waitForExistence(timeout: 20))
        search.tap()
        let hybrid = app.buttons["ocean, #0284c7"]
        XCTAssertTrue(hybrid.waitForExistence(timeout: 8))
        hybrid.swipeLeft(velocity: .slow)
        let delete = app.buttons["Delete"].firstMatch
        if delete.exists { delete.tap() }
        XCTAssertTrue(hybrid.waitForNonExistence(timeout: 8))
        app.buttons["#df7653"].tap()
        XCTAssertTrue(app.buttons["Coral result"].waitForExistence(timeout: 8))
    }

    @MainActor func testRecentSearchSubmissionAndClear() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let search = tab("Search", in: app)
        XCTAssertTrue(search.waitForExistence(timeout: 20))
        search.tap()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(app.buttons["woodland"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Ocean photography"].exists)
        snapshot("Recent searches")
        let woodland = app.buttons["woodland"]
        woodland.swipeLeft(velocity: .slow)
        let delete = app.buttons["Delete"].firstMatch
        if delete.exists { delete.tap() }
        XCTAssertTrue(woodland.waitForNonExistence(timeout: 8))
        XCTAssertTrue(app.buttons["ocean waves"].exists)
        field.tap()
        field.typeText("ocean")
        app.keyboards.buttons["Search"].tap()
        XCTAssertTrue(app.buttons["Ocean result"].waitForExistence(timeout: 8))
        field.tap()
        field.buttons.firstMatch.tap()
        let savedQuery = app.buttons["ocean"]
        XCTAssertTrue(savedQuery.waitForExistence(timeout: 8))
        savedQuery.tap()
        XCTAssertTrue(app.buttons["Ocean result"].waitForExistence(timeout: 8))
        field.tap()
        field.buttons.firstMatch.tap()
        app.buttons["Clear"].tap()
        XCTAssertTrue(savedQuery.waitForNonExistence(timeout: 8))
        XCTAssertFalse(app.buttons["woodland"].exists)
    }

    @MainActor func testSearchUsesOrganizeCollectionScope() {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()
        let architecture = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(architecture.waitForExistence(timeout: 8))
        architecture.tap()
        let search = app.buttons["Search library"]
        XCTAssertTrue(search.waitForExistence(timeout: 8))
        search.tap()
        let filter = app.buttons["Edit search scope"]
        XCTAssertTrue(filter.waitForExistence(timeout: 8))
        XCTAssertEqual(filter.value as? String, "Architecture")
        filter.tap()
        let root = app.buttons.matching(NSPredicate(format: "label == %@ AND identifier != %@", "Architecture", "BackButton")).firstMatch
        XCTAssertTrue(root.waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Interiors"].exists)
        root.tap()
        let sectionPage = app.navigationBars["Architecture"]
        XCTAssertTrue(sectionPage.waitForExistence(timeout: 8))
        let whole = app.buttons["Whole collection"]
        XCTAssertTrue(whole.isSelected)
        whole.tap()
        let section = app.buttons["Interiors"]
        XCTAssertTrue(section.waitForExistence(timeout: 8))
        section.tap()
        XCTAssertTrue(section.isSelected)
        snapshot("Search collection sections")
        sectionPage.buttons.firstMatch.tap()
        let collectionFilter = app.textFields["Filter collections"]
        XCTAssertTrue(collectionFilter.waitForExistence(timeout: 8))
        collectionFilter.tap()
        collectionFilter.typeText("inter")
        XCTAssertTrue(app.buttons["Architecture › Interiors"].waitForExistence(timeout: 5))
        snapshot("Library section matches")
        collectionFilter.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 5))
        collectionFilter.typeText("Typography")
        let typography = app.buttons["Typography"]
        XCTAssertTrue(typography.waitForExistence(timeout: 8))
        XCTAssertEqual(typography.value as? String, "12 saves")
        snapshot("Search filters with thumbnails")
        typography.tap()
        app.buttons["Done"].tap()
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 8))
        field.tap()
        field.typeText("poster")
        XCTAssertTrue(app.buttons["Filtered poster result"].waitForExistence(timeout: 8))
        snapshot("Search two collections")
        filter.tap()
        let clear = app.buttons["Clear filters"]
        XCTAssertTrue(clear.waitForExistence(timeout: 8))
        clear.tap()
        app.buttons["Done"].tap()
        XCTAssertTrue(app.buttons["Filtered poster result"].waitForNonExistence(timeout: 8))
        XCTAssertEqual(filter.value as? String, "Library")
    }

    @MainActor func testSearchShowsSharedColorAllowanceAndLibraryGate() {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-color-trial"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()
        app.buttons["Search library"].tap()
        XCTAssertTrue(app.staticTexts["Supporter feature"].waitForExistence(timeout: 8))
        app.buttons["Search by color"].tap()
        XCTAssertTrue(app.staticTexts["5 free color searches remaining."].waitForExistence(timeout: 8))
        snapshot("Color search allowance")
        app.buttons["Apply"].tap()
        XCTAssertTrue(app.buttons["Blue library result"].waitForExistence(timeout: 8))
    }

    @MainActor func testExploreSelectorStaysVisibleWhileScrolling() throws {
        let app = XCUIApplication()
        app.launch()
        let selector = app.segmentedControls["feedTabs"]
        guard selector.waitForExistence(timeout: 20) else { throw XCTSkip("Explore requires a signed-in session.") }
        selector.buttons["Discover"].tap()
        guard app.buttons["saveTile"].firstMatch.waitForExistence(timeout: 25) else { throw XCTSkip("Public feed unavailable") }
        app.swipeUp()
        XCTAssertTrue(selector.isHittable)
        app.swipeDown()
        XCTAssertTrue(selector.isHittable)
    }

    @MainActor func testCollectionFeedUsesOwnSectionsAndFavourites() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()

        let feedTabs = app.segmentedControls["feedTabs"]
        let collection = feedTabs.buttons["Collection"]
        XCTAssertTrue(collection.waitForExistence(timeout: 20))
        collection.tap()
        let chooser = app.buttons["Choose feed collection"]
        if !app.segmentedControls.buttons["My collections"].waitForExistence(timeout: 3) {
            XCTAssertTrue(chooser.waitForExistence(timeout: 8))
            chooser.tap()
        }
        let interiors = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Interiors")).firstMatch
        XCTAssertTrue(interiors.waitForExistence(timeout: 8))
        interiors.tap()
        XCTAssertTrue(app.buttons["Interiors recommendation"].waitForExistence(timeout: 8))
        XCTAssertTrue(collection.isSelected)

        XCTAssertEqual(chooser.value as? String, "Interiors")
        XCTAssertGreaterThanOrEqual(chooser.frame.height, 44)
        XCTAssertGreaterThan(chooser.frame.midY, app.frame.midY)
        if UIDevice.current.userInterfaceIdiom == .phone {
            XCTAssertLessThanOrEqual(chooser.frame.maxY, app.tabBars.firstMatch.frame.minY + 2)
        }
        let chooserY = chooser.frame.midY
        snapshot("Explore collection above tab bar")
        app.swipeUp()
        XCTAssertTrue(feedTabs.isHittable)
        XCTAssertTrue(chooser.isHittable)
        XCTAssertEqual(chooser.frame.midY, chooserY, accuracy: 5)
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.42))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.65)))
        XCTAssertTrue(feedTabs.isHittable)
        XCTAssertTrue(chooser.waitForExistence(timeout: 5))
        XCTAssertEqual(chooser.frame.midY, chooserY, accuracy: 5)
        chooser.tap()
        app.segmentedControls.buttons["Favourites"].firstMatch.tap()
        let gardens = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "City gardens")).firstMatch
        XCTAssertTrue(gardens.waitForExistence(timeout: 8))
        gardens.tap()
        XCTAssertTrue(app.buttons["Garden recommendation"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Interiors recommendation"].exists)
        XCTAssertEqual(chooser.value as? String, "City gardens")

        app.terminate()
        app.launch()
        XCTAssertTrue(collection.waitForExistence(timeout: 20))
        collection.tap()
        XCTAssertTrue(app.buttons["Garden recommendation"].waitForExistence(timeout: 8))
        XCTAssertEqual(chooser.value as? String, "City gardens")
        XCTAssertFalse(app.segmentedControls.buttons["My collections"].exists)
    }

    @MainActor func testSignInLayoutAndHandleEntry() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-signed-out"]
        app.launch()
        XCTAssertTrue(app.staticTexts["Welcome back"].waitForExistence(timeout: 20))
        XCTAssertFalse(app.tabBars.firstMatch.exists)
        XCTAssertFalse(tab("Explore", in: app).exists)
        for provider in ["Bluesky", "Eurosky", "Blacksky"] {
            XCTAssertTrue(app.buttons["Log in with \(provider)"].exists)
        }
        XCTAssertTrue(app.descendants(matching: .any)["Sign up"].firstMatch.exists)
        let submit = app.buttons["Log in"]
        XCTAssertFalse(submit.isEnabled)
        snapshot("Native sign-in")

        let field = app.textFields["Handle or PDS URL"]
        field.tap()
        field.typeText("sample.example")
        XCTAssertEqual(field.value as? String, "sample.example")
        XCTAssertTrue(submit.isEnabled)
    }

    @MainActor private func openSafetyProfile(_ app: XCUIApplication) {
        continueAfterFailure = false
        app.launchArguments.append("--test-library")
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        let followers = app.buttons["1 Follower"]
        XCTAssertTrue(followers.waitForExistence(timeout: 8))
        followers.tap()
        let person = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Casey")).firstMatch
        XCTAssertTrue(person.waitForExistence(timeout: 8))
        person.tap()
    }

    @MainActor func testBlockPermissionAlert() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-block-permission")
        openSafetyProfile(app)
        app.buttons["Profile options"].tap()
        app.buttons["Block @friend.example"].tap()
        let block = app.buttons["Block user"]
        XCTAssertTrue(block.waitForExistence(timeout: 8))
        block.tap()
        let alert = app.alerts["Sign in again?"]
        XCTAssertTrue(alert.waitForExistence(timeout: 5))
        XCTAssertTrue(alert.buttons["Sign in again"].exists)
        XCTAssertTrue(alert.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "@library.example")).firstMatch.exists)
        snapshot("Block permission alert")
        alert.buttons["Cancel"].tap()
        XCTAssertTrue(block.isHittable)
        XCTAssertFalse(app.buttons["Sign in again"].exists)

    }

    @MainActor func testSupporterOptions() throws {
        let store = try SKTestSession(configurationFileNamed: "Currents")
        store.disableDialogs = true
        store.clearTransactions()
        defer { store.clearTransactions() }
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-apple"]
        app.launch()
        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        app.buttons["Subscription"].tap()
        XCTAssertTrue(app.buttons["Subscribe"].waitForExistence(timeout: 12))
        XCTAssertTrue(app.buttons["Restore purchases"].exists)
        snapshot("StoreKit monthly")
        let annual = app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "Yearly")).firstMatch
        annual.tap()
        XCTAssertTrue(annual.isSelected)
        // Let the selection animation finish before capturing the review screenshot.
        Thread.sleep(forTimeInterval: 0.5)
        snapshot("StoreKit yearly")
        try XCTSkipUnless(store.disableDialogs, "This simulator does not support local StoreKit purchases")
        app.buttons["Subscribe"].tap()
        XCTAssertTrue(app.buttons["Manage Apple subscription"].waitForExistence(timeout: 12))
        snapshot("StoreKit purchase complete")
    }

    @MainActor func testAppleSubscription() {
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-apple", "--test-subscribed"]
        app.launch()
        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        app.buttons["Subscription"].tap()
        XCTAssertTrue(app.buttons["Manage Apple subscription"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Subscribe"].exists)
        snapshot("StoreKit active")
        app.navigationBars.buttons.firstMatch.tap()
        app.buttons["Account"].tap()
        app.buttons["Delete account"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["Manage Apple subscription"].firstMatch.waitForExistence(timeout: 8))
        XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "remaining paid time")).firstMatch.exists)
    }

    @MainActor func testPrivacyAndSupportLinks() {
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--staging"]
        app.launch()
        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        XCTAssertTrue(app.navigationBars["Settings"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["support@currents.is"].exists)
        snapshot("Privacy settings")
        let safari = XCUIApplication(bundleIdentifier: "com.apple.mobilesafari")
        for title in ["Privacy Policy", "Terms of Service"] {
            app.descendants(matching: .any)[title].firstMatch.tap()
            XCTAssertTrue(safari.wait(for: .runningForeground, timeout: 8))
            XCTAssertTrue(safari.webViews.descendants(matching: .any)[title].firstMatch.waitForExistence(timeout: 12))
            app.activate()
        }
    }

    @MainActor func testAccountActions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--test-library"]
        for title in ["Deactivate account", "Delete account", "Delete account"] {
            let pending = app.launchArguments.contains("--test-deletion-pending")
            app.launch()
            tab("Profile", in: app).tap()
            app.buttons["Settings"].tap()
            app.buttons["Account"].tap()
            XCTAssertTrue(app.buttons[title].waitForExistence(timeout: 8))
            if title == "Deactivate account" {
                snapshot("Account settings")
                app.buttons["Sign out"].tap()
                XCTAssertTrue(app.staticTexts["Sign out of Currents?"].waitForExistence(timeout: 4))
                snapshot("Sign out from settings")
                // iOS 26 dismisses the anchored confirmation with an outside tap.
                app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.22)).tap()
                app.buttons[title].tap()
                XCTAssertTrue(app.alerts.buttons[title].waitForExistence(timeout: 4))
                snapshot("Confirm deactivation")
                app.alerts.buttons["Cancel"].tap()
                app.buttons[title].tap()
                app.alerts.buttons[title].tap()
                XCTAssertTrue(app.staticTexts["Welcome back"].waitForExistence(timeout: 8))
                app.terminate()
                continue
            }
            app.buttons[title].tap()
            XCTAssertTrue(app.navigationBars[title].waitForExistence(timeout: 8))
            let notice = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "remaining paid time")).firstMatch
            if title == "Delete account" && !pending {
                XCTAssertTrue(notice.waitForExistence(timeout: 8))
            } else {
                XCTAssertFalse(notice.exists)
            }
            snapshot(title)
            app.buttons[title].firstMatch.tap()
            app.alerts.buttons["Cancel"].tap()
            app.buttons[title].firstMatch.tap()
            app.alerts.buttons[title].tap()
            if pending {
                XCTAssertTrue(app.staticTexts["Deleting your account"].waitForExistence(timeout: 8))
                snapshot("Deletion pending")
            } else {
                XCTAssertTrue(app.staticTexts["Account deleted"].waitForExistence(timeout: 8))
                snapshot("Deletion confirmed")
                app.buttons["Done"].tap()
                app.launchArguments += ["--test-deletion-pending", "--test-color-trial"]
            }
            app.terminate()
        }
    }

    @MainActor func testWebsiteModerationPreferences() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-moderation"]
        app.launch()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 20))
        XCTAssertFalse(app.buttons["Sensitive example"].exists)
        XCTAssertFalse(app.buttons["Sensitive image"].exists)
        XCTAssertTrue(app.buttons["Pending AI"].exists)
        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        app.buttons["Moderation"].tap()
        XCTAssertTrue(app.buttons["Blocked accounts"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Porn"].exists)
        XCTAssertFalse(app.buttons["Graphic violence"].exists)
        snapshot("Website moderation settings")
        app.navigationBars["Moderation"].buttons["Save"].tap()
        XCTAssertTrue(app.staticTexts["Preferences saved."].waitForExistence(timeout: 8))
        app.terminate()
        app.launchArguments.append("--test-mixed-preferences")
        app.launch()
        XCTAssertTrue(app.buttons["Sensitive example"].waitForExistence(timeout: 20))
        XCTAssertFalse(app.buttons["Sensitive image"].exists)
        XCTAssertFalse(app.buttons["Pending violence"].exists)
    }

    @MainActor func testBlockAndUnblockAccount() {
        let app = XCUIApplication()
        openSafetyProfile(app)
        app.buttons["Profile options"].tap()
        app.buttons["Report user"].tap()
        let next = app.buttons["Next"]
        XCTAssertTrue(next.waitForExistence(timeout: 8))
        XCTAssertFalse(next.isEnabled)
        app.buttons["Spam or scams"].tap()
        app.buttons["Impersonation"].tap()
        snapshot("Account report reasons")
        next.tap()
        let submit = app.buttons["Submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 8))
        XCTAssertTrue(submit.isEnabled)
        XCTAssertTrue(app.staticTexts["• Spam or scams\n• Impersonation"].exists)
        snapshot("Review account report")
        let detail = app.textViews["Add more detail"]
        detail.tap()
        detail.typeText("Test account report")
        submit.tap()
        XCTAssertTrue(app.staticTexts["Report sent"].waitForExistence(timeout: 8))
        app.buttons["Profile options"].tap()
        app.buttons["Block @friend.example"].tap()
        let block = app.buttons["Block user"]
        XCTAssertTrue(block.waitForExistence(timeout: 8))
        snapshot("Confirm account block")
        block.tap()
        XCTAssertTrue(app.buttons["Settings"].waitForExistence(timeout: 8))
        app.buttons["Settings"].tap()
        app.buttons["Moderation"].tap()
        XCTAssertTrue(app.buttons["Blocked accounts"].waitForExistence(timeout: 5))
        snapshot("Moderation settings")
        app.buttons["Blocked accounts"].tap()
        XCTAssertTrue(app.buttons["Unblock"].waitForExistence(timeout: 8))
        snapshot("Blocked accounts")
        app.buttons["Unblock"].tap()
        app.alerts.buttons["Unblock"].tap()
        XCTAssertTrue(app.staticTexts["User unblocked"].waitForExistence(timeout: 8))
    }

    @MainActor func testProfileRelationshipsAndCollectionFavourite() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        let followers = app.buttons["1 Follower"]
        XCTAssertTrue(followers.waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["1 Following"].exists)
        followers.tap()
        let person = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Casey")).firstMatch
        XCTAssertTrue(person.waitForExistence(timeout: 8))
        person.tap()
        let follow = app.buttons["Follow"]
        XCTAssertTrue(follow.waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["@friend.example · she/her"].exists)
        XCTAssertTrue(app.buttons.matching(identifier: "collectionCover").firstMatch.waitForExistence(timeout: 8))
        let followingCount = app.buttons["4 Following"]
        XCTAssertTrue(followingCount.exists)
        XCTAssertLessThan(abs(follow.frame.minX - followingCount.frame.maxX), 24)
        let followHeight = follow.frame.height
        snapshot("Other user profile - Follow")
        follow.tap()
        let following = app.buttons["Following"]
        XCTAssertTrue(following.waitForExistence(timeout: 8))
        XCTAssertEqual(following.frame.height, followHeight, accuracy: 2)
        XCTAssertTrue(app.buttons["3 Followers"].exists)
        snapshot("Other user profile - Following")
        following.tap()
        XCTAssertTrue(follow.waitForExistence(timeout: 8))
        app.buttons["4 Following"].tap()
        let list = app.navigationBars["Following"]
        XCTAssertTrue(list.waitForExistence(timeout: 8))
        XCTAssertTrue(person.waitForExistence(timeout: 8))
        list.buttons.element(boundBy: 0).tap()
        let garden = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "City gardens")).firstMatch
        XCTAssertTrue(garden.waitForExistence(timeout: 8))
        garden.tap()
        let star = app.buttons["Add to favourites"]
        XCTAssertTrue(star.waitForExistence(timeout: 8))
        star.tap()
        let remove = app.buttons["Remove from favourites"]
        XCTAssertTrue(remove.waitForExistence(timeout: 8))
        snapshot("Favourite collection star")
        remove.tap()
        XCTAssertTrue(star.waitForExistence(timeout: 8))
    }

    @MainActor func testEditProfileFromMoreMenu() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library"]
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        let more = app.buttons["More profile options"]
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        more.tap()
        for item in ["Blog", "Feedback", "Sign out"] {
            XCTAssertTrue(app.buttons[item].exists)
        }
        XCTAssertFalse(app.buttons["Import from Pinterest"].exists)
        snapshot("Profile More menu")
        app.buttons["Edit profile"].tap()
        let editor = app.navigationBars["Edit profile"]
        XCTAssertTrue(editor.waitForExistence(timeout: 8))
        let name = app.textFields["Display name"]
        XCTAssertTrue(name.waitForExistence(timeout: 8))
        XCTAssertEqual(name.value as? String, "Library")
        XCTAssertEqual(app.textFields["Pronouns"].value as? String, "they/them")
        XCTAssertEqual(app.textFields["Website"].value as? String, "https://library.example")
        editor.buttons["Cancel"].tap()
        XCTAssertTrue(app.staticTexts["Library"].isHittable)

        more.tap()
        app.buttons["Edit profile"].tap()
        XCTAssertTrue(name.waitForExistence(timeout: 8))
        name.tap()
        name.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: "Library".count) + "Edited Library")
        XCTAssertEqual(name.value as? String, "Edited Library")
        editor.buttons["Save"].tap()
        XCTAssertTrue(app.staticTexts["Edited Library"].waitForExistence(timeout: 8))
        XCTAssertFalse(editor.exists)

        more.tap()
        app.buttons["Sign out"].tap()
        snapshot("Sign out from profile")
        app.buttons["Sign out"].firstMatch.tap()
        XCTAssertTrue(app.staticTexts["Welcome back"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.tabBars.firstMatch.exists)
    }

    @MainActor func testSharedPhotos() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-upload", "--test-share", "--test-share-photos"]
        app.launch()
        XCTAssertTrue(app.navigationBars["Image details"].waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["Photo Library"].exists)
        app.buttons["Next"].tap()
        app.buttons["Apply to all"].tap()
        app.buttons["Next"].tap()
        app.buttons["Architecture"].firstMatch.tap()
        app.buttons["Interiors"].firstMatch.tap()
        app.navigationBars.buttons["Save"].tap()
        XCTAssertTrue(app.staticTexts["Share closed"].waitForExistence(timeout: 8))
    }

    @MainActor func testSharedTextLink() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-upload", "--test-profile-preview", "--test-share", "--test-share-text"]
        app.launch()
        XCTAssertTrue(app.navigationBars["Image details"].waitForExistence(timeout: 10))
        snapshot("Share details")
        app.buttons["Next"].tap()
        app.buttons["Create collection"].tap()
        app.textFields["Collection name"].tap()
        app.textFields["Collection name"].typeText("New collection")
        let description = app.descendants(matching: .any)["Collection description"].firstMatch
        description.tap()
        description.typeText("Design ideas")
        app.buttons["Create"].tap()
        let save = app.navigationBars.buttons["Save"]
        XCTAssertTrue(save.waitForExistence(timeout: 5))
        XCTAssertTrue(save.isEnabled)
        save.tap()
        XCTAssertTrue(app.staticTexts["Share closed"].waitForExistence(timeout: 8))
    }

    @MainActor func testSharedWebpage() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-upload", "--test-profile-preview", "--test-share"]
        app.launch()
        let tile = app.buttons["uploadImage-1"]
        XCTAssertTrue(tile.waitForExistence(timeout: 10))
        tile.press(forDuration: 1)
        XCTAssertTrue(app.staticTexts["0 selected"].exists)
        tile.tap()
        snapshot("Share selection")
        app.buttons["Next"].tap()
        let alt = app.descendants(matching: .any)["uploadAlt"].firstMatch
        alt.tap()
        alt.typeText("Glazed teapot")
        let note = app.textFields["Add a note"]
        note.tap()
        note.typeText("Morning tea")
        app.buttons["Next"].tap()
        app.buttons["uploadUnsorted"].tap()
        snapshot("Share destination")
        app.navigationBars.buttons["Save"].tap()
        XCTAssertTrue(app.staticTexts["Share closed"].waitForExistence(timeout: 8))
    }

    @MainActor private func openUpload() -> XCUIApplication {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["--test-library", "--test-upload", "--test-profile-preview"]
        app.launch()
        tab("Organize", in: app).tap()
        app.buttons["Add"].tap()
        app.buttons["Upload images"].tap()
        XCTAssertTrue(app.buttons["Web URL"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Photo Library"].exists)
        XCTAssertFalse(app.buttons["Browse Files"].exists)
        XCTAssertGreaterThan(app.navigationBars["Upload images"].frame.minY, app.frame.height * 0.5)
        snapshot("Upload sources")
        return app
    }

    @MainActor private func uploadFromWeb(_ url: String) -> XCUIApplication {
        let app = openUpload()
        app.buttons["Web URL"].tap()
        let field = app.textFields["Website or image URL"]
        field.tap()
        field.typeText(url)
        app.buttons["Find images"].tap()
        return app
    }

    @MainActor func testPhotoUpload() throws {
        let app = openUpload()
        app.buttons["Photo Library"].tap()
        let image = app.images["PXGGridLayout-Info"].firstMatch
        guard image.waitForExistence(timeout: 8) else { throw XCTSkip("Requires a simulator with a photo in the system picker.") }
        // The system Photos picker exposes the image as a non-hittable accessibility element.
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: image.frame.midX, dy: image.frame.midY)).tap()
        let second = app.images.matching(identifier: "PXGGridLayout-Info").element(boundBy: 1)
        if second.exists {
            app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: second.frame.midX, dy: second.frame.midY)).tap()
        }
        let done = app.navigationBars["Photos"].buttons["Done"]
        done.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        XCTAssertTrue(app.navigationBars["Image details"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.navigationBars["Select images"].exists)
        snapshot("Upload photo details")
        app.buttons["Next"].tap()
        if app.navigationBars["Content labels"].waitForExistence(timeout: 2) {
            app.buttons["Next"].tap()
        }
        app.buttons["uploadUnsorted"].tap()
        app.navigationBars.buttons["Save"].tap()
        XCTAssertTrue(app.buttons["Add"].waitForExistence(timeout: 8))
    }

    @MainActor func testUploadDismissal() {
        let app = uploadFromWeb("https://example.com/gallery")
        let first = app.buttons["uploadImage-0"]
        XCTAssertTrue(first.waitForExistence(timeout: 8))
        first.tap()
        XCTAssertLessThan(app.navigationBars["Select images"].frame.minY, app.frame.height * 0.25)
        snapshot("Unedited selection")
        func pullDown(_ title: String) {
            let start = app.navigationBars[title].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25))
            start.press(forDuration: 0.08, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.95)))
        }
        pullDown("Select images")
        XCTAssertTrue(app.buttons["Upload images"].waitForNonExistence(timeout: 4))
        XCTAssertTrue(first.waitForNonExistence(timeout: 5))
        app.buttons["Add"].tap()
        app.buttons["Upload images"].tap()
        app.buttons["Web URL"].tap()
        let field = app.textFields["Website or image URL"]
        field.tap()
        field.typeText("https://example.com/single")
        app.buttons["Find images"].tap()
        let alt = app.descendants(matching: .any)["uploadAlt"].firstMatch
        XCTAssertTrue(alt.waitForExistence(timeout: 5))
        XCTAssertLessThan(app.navigationBars["Image details"].frame.minY, app.frame.height * 0.25)
        alt.tap()
        alt.typeText("Blue poster")
        app.navigationBars["Image details"].tap()
        snapshot("Edited selection")
        pullDown("Image details")
        XCTAssertTrue(app.alerts.buttons["Keep editing"].waitForExistence(timeout: 4))
        snapshot("Discard confirmation")
        app.alerts.buttons["Keep editing"].tap()
        XCTAssertTrue(app.navigationBars["Image details"].exists)
        XCTAssertEqual(alt.value as? String, "Blue poster")
        pullDown("Image details")
        app.alerts.buttons["Discard"].tap()
        XCTAssertTrue(app.buttons["Add"].waitForExistence(timeout: 5))
    }

    @MainActor func testSingleImageUpload() {
        let app = uploadFromWeb("https://example.com/single")
        XCTAssertTrue(app.navigationBars["Image details"].waitForExistence(timeout: 8))
        app.buttons["Content labels"].tap()
        XCTAssertTrue(app.switches["Nudity"].waitForExistence(timeout: 4))
        app.buttons["Next"].tap()
        app.buttons["Create collection"].tap()
        app.textFields["Collection name"].tap()
        app.textFields["Collection name"].typeText("New collection")
        let description = app.descendants(matching: .any)["Collection description"].firstMatch
        description.tap()
        description.typeText("Design ideas")
        snapshot("New collection description")
        app.buttons["Create"].tap()
        let save = app.navigationBars.buttons["Save"]
        XCTAssertTrue(save.waitForExistence(timeout: 5))
        save.tap()
        let progress = app.staticTexts["Saved 0 of 1"]
        XCTAssertTrue(progress.waitForExistence(timeout: 3))
        app.navigationBars["Save in…"].swipeDown()
        XCTAssertTrue(progress.exists)
        XCTAssertFalse(app.alerts.firstMatch.exists)
        XCTAssertTrue(app.buttons["Add"].waitForExistence(timeout: 8))
    }

    @MainActor func testUploadFlow() {
        let app = uploadFromWeb("https://example.com/gallery")
        let first = app.buttons["uploadImage-0"]
        XCTAssertTrue(first.waitForExistence(timeout: 8))
        first.press(forDuration: 1.8)
        XCTAssertTrue(app.staticTexts["0 selected"].exists)
        first.tap()
        app.buttons["uploadImage-1"].tap()
        XCTAssertTrue(app.staticTexts["2 selected"].exists)
        snapshot("Upload selection")
        app.buttons["Next"].tap()
        let alt = app.descendants(matching: .any)["uploadAlt"].firstMatch
        XCTAssertTrue(alt.waitForExistence(timeout: 4))
        snapshot("Upload details")
        alt.tap()
        alt.typeText("Blue poster")
        app.buttons["Next"].tap()
        app.buttons["Apply to all"].tap()
        snapshot("Upload labels")
        app.buttons["Next"].tap()
        app.buttons["Architecture"].firstMatch.tap()
        app.buttons["Interiors"].firstMatch.tap()
        snapshot("Upload destination")
        app.navigationBars.buttons["Save"].tap()
        XCTAssertTrue(app.alerts.buttons["OK"].waitForExistence(timeout: 5))
        app.alerts.buttons["OK"].tap()
        app.navigationBars.buttons["Retry"].tap()
        XCTAssertTrue(app.buttons["Add"].waitForExistence(timeout: 8))
    }

    @MainActor func testPinterestImportFromOrganize() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-pinterest-import"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()

        func openImport() {
            let add = app.buttons["Add"]
            XCTAssertTrue(add.waitForExistence(timeout: 8))
            add.tap()
            XCTAssertTrue(app.buttons["Create collection"].exists)
            XCTAssertTrue(app.buttons["Upload images"].exists)
            app.buttons["Import from Pinterest"].tap()
        }

        openImport()
        let sheet = app.navigationBars["Import from Pinterest"]
        let input = app.textFields["Pinterest username or link"]
        XCTAssertTrue(input.waitForExistence(timeout: 8))
        input.tap()
        input.typeText("https://www.pinterest.com/sample/")
        sheet.buttons["Load boards"].tap()
        let travel = app.buttons["pinterestBoard.travel"]
        XCTAssertTrue(travel.waitForExistence(timeout: 8))
        travel.tap()
        XCTAssertFalse(travel.isSelected)
        snapshot("Pinterest board selection")
        sheet.buttons["Import"].tap()
        let resume = app.buttons["Continue setup"]
        XCTAssertTrue(resume.waitForExistence(timeout: 8))
        resume.tap()
        XCTAssertTrue(app.staticTexts["1 of 2 images saved"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["Saving images…"].exists)
        XCTAssertTrue(app.staticTexts["Imports continue in the background."].exists)
        let boardDetails = app.buttons["View board details"]
        boardDetails.tap()
        XCTAssertTrue(app.staticTexts["Design archive › Type"].waitForExistence(timeout: 5))
        snapshot("Pinterest boards saving")
        XCTAssertTrue(app.staticTexts["2 images saved"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["Pinterest didn’t return 1 save."].firstMatch.exists)
        snapshot("Pinterest import progress")
        let retry = app.buttons["Retry missing images"]
        XCTAssertTrue(retry.waitForExistence(timeout: 5), app.debugDescription)
        sheet.buttons["Close"].tap()

        openImport()
        XCTAssertTrue(input.waitForExistence(timeout: 8))
        XCTAssertFalse(app.staticTexts["2 images saved"].exists)
        app.buttons["View import history"].tap()
        XCTAssertTrue(app.navigationBars["Import history"].waitForExistence(timeout: 8))
        let previous = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "@sample")).firstMatch
        XCTAssertTrue(previous.waitForExistence(timeout: 8))
        previous.tap()
        XCTAssertTrue(retry.waitForExistence(timeout: 8))
        retry.tap()
        XCTAssertTrue(app.staticTexts["3 images saved"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["Import complete."].exists)
        let start = app.buttons["Start new import"]
        XCTAssertTrue(start.exists)
        XCTAssertGreaterThan(start.frame.midX, app.frame.midX)
        boardDetails.tap()
        XCTAssertTrue(app.staticTexts["Design archive › Type"].waitForExistence(timeout: 5))
        snapshot("Pinterest retry complete")
    }

    @MainActor func testScrollingProfilePreviews() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-profile-preview"]
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        let bio = app.staticTexts["Archive of printed matter"]
        XCTAssertTrue(bio.waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["@library.example · they/them"].exists)
        XCTAssertTrue(app.buttons.matching(identifier: "collectionCover").firstMatch.waitForExistence(timeout: 8))
        let heading = app.staticTexts["Library"]
        XCTAssertTrue(heading.isHittable)
        XCTAssertFalse(app.navigationBars["Library"].exists)
        snapshot("Expanded profile")
        app.swipeUp()
        XCTAssertFalse(bio.isHittable)
        let compactTitle = app.navigationBars["Library"]
        XCTAssertTrue(compactTitle.waitForExistence(timeout: 5))
        XCTAssertFalse(compactTitle.staticTexts["@library.example"].exists)
        snapshot("Scrolled profile")
        let picker = app.segmentedControls["profilePinnedTabs"]
        XCTAssertTrue(picker.isHittable)
        XCTAssertLessThan(abs(picker.frame.minY - compactTitle.frame.maxY), 24)
        picker.buttons["Unsorted"].tap()
        XCTAssertTrue(bio.waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Unsorted image"].waitForExistence(timeout: 8))
        snapshot("Unsorted profile")
        app.swipeUp()
        XCTAssertFalse(bio.isHittable)
        XCTAssertTrue(compactTitle.waitForExistence(timeout: 5))
        XCTAssertTrue(picker.isHittable)
        XCTAssertLessThan(abs(picker.frame.minY - compactTitle.frame.maxY), 24)
    }

    @MainActor func testProfileCoversAndOrganizeCollections() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        let cover = app.buttons.matching(identifier: "collectionCover").firstMatch
        XCTAssertTrue(cover.waitForExistence(timeout: 12))
        snapshot("Profile collections")

        tab("Organize", in: app).tap()
        let tabs = app.segmentedControls["organizeTabs"]
        let libraryTile = app.buttons["Sample poster"]
        XCTAssertTrue(tabs.waitForExistence(timeout: 8))
        XCTAssertTrue(tabs.buttons["Collections"].isSelected)
        XCTAssertLessThan(tabs.buttons["Collections"].frame.midX, tabs.buttons["All"].frame.midX)
        tabs.buttons["All"].tap()
        XCTAssertTrue(libraryTile.waitForExistence(timeout: 8))
        XCTAssertTrue(tabs.buttons["All"].isSelected)
        XCTAssertTrue(app.buttons["Add"].exists)
        snapshot("Organize all saves")
        app.swipeUp()
        XCTAssertTrue(tabs.isHittable)
        app.swipeDown()
        XCTAssertTrue(tabs.isHittable)
        tabs.buttons["Collections"].tap()

        let unsorted = app.buttons["Unsorted"]
        let unsortedImage = app.buttons["Unsorted image"]
        XCTAssertTrue(unsortedImage.waitForExistence(timeout: 8))
        snapshot("Organize collections")
        let unsortedRail = app.scrollViews["unsortedRail"]
        XCTAssertTrue(unsortedRail.exists)
        let firstImageX = unsortedImage.frame.midX
        unsortedRail.swipeLeft()
        XCTAssertTrue(!unsortedImage.exists || unsortedImage.frame.midX < firstImageX)
        unsorted.tap()
        XCTAssertTrue(app.navigationBars["Unsorted"].waitForExistence(timeout: 8))
        XCTAssertTrue(unsortedImage.waitForExistence(timeout: 8))
        app.navigationBars.buttons.element(boundBy: 0).tap()

        let architecture = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(architecture.waitForExistence(timeout: 8))
        XCTAssertTrue(architecture.label.contains("12 saves · 9 sections"))
        architecture.tap()
        XCTAssertTrue(app.navigationBars["Architecture"].waitForExistence(timeout: 8))
        let interiors = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Interiors")).firstMatch
        XCTAssertTrue(interiors.waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Architecture save"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["Sections"].exists)
        snapshot("Collection sections and saves")
        let sectionRail = app.scrollViews["sectionRail"]
        XCTAssertTrue(sectionRail.exists)
        let firstSectionX = interiors.frame.midX
        sectionRail.swipeLeft()
        XCTAssertTrue(!interiors.exists || interiors.frame.midX < firstSectionX)
        sectionRail.swipeRight()
        interiors.tap()
        XCTAssertTrue(app.navigationBars["Interiors"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Interiors save"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.staticTexts["Sections"].exists)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.navigationBars["Architecture"].waitForExistence(timeout: 8))

        let saves = app.staticTexts["Saves"]
        app.swipeUp()
        app.swipeUp()
        let galleryTop = app.navigationBars["Architecture"].frame.maxY
        XCTAssertTrue(!saves.exists || saves.frame.maxY < galleryTop)
        let sections = app.staticTexts["Sections"]
        XCTAssertTrue(!sections.exists || sections.frame.maxY < galleryTop)

        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(unsorted.waitForExistence(timeout: 8))
        app.swipeUp()
        XCTAssertTrue(tabs.isHittable)
        let collectionsHeading = app.scrollViews.staticTexts["Collections"].firstMatch
        app.swipeUp()
        XCTAssertTrue(!collectionsHeading.exists || collectionsHeading.frame.maxY < tabs.frame.maxY)
        app.swipeDown()
        XCTAssertTrue(tabs.isHittable)
    }

    @MainActor func testPullToRefreshReloadsExploreOrganizeAndProfile() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()

        let feedTabs = app.segmentedControls["feedTabs"]
        XCTAssertTrue(feedTabs.waitForExistence(timeout: 20))
        feedTabs.buttons["Discover"].tap()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(app.buttons["General refreshed"].waitForExistence(timeout: 8))
        feedTabs.buttons["For you"].tap()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(app.buttons["Personal refreshed"].waitForExistence(timeout: 8))

        feedTabs.buttons["Collection"].tap()
        let chooser = app.buttons["Choose feed collection"]
        if !app.segmentedControls.buttons["My collections"].waitForExistence(timeout: 3) {
            XCTAssertTrue(chooser.waitForExistence(timeout: 8))
            chooser.tap()
        }
        let interiors = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Interiors")).firstMatch
        XCTAssertTrue(interiors.waitForExistence(timeout: 8))
        interiors.tap()
        XCTAssertTrue(app.buttons["Interiors recommendation"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(app.buttons["Interiors recommendation refreshed"].waitForExistence(timeout: 8))

        let refreshedCover = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture refreshed")).firstMatch
        tab("Organize", in: app).tap()
        XCTAssertTrue(app.buttons["Unsorted image"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(refreshedCover.waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Unsorted refreshed"].waitForExistence(timeout: 8))
        app.segmentedControls["organizeTabs"].buttons["All"].tap()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(app.buttons["Library refreshed"].waitForExistence(timeout: 8))

        tab("Profile", in: app).tap()
        XCTAssertTrue(app.buttons.matching(identifier: "collectionCover").firstMatch.waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(refreshedCover.waitForExistence(timeout: 8))
        app.segmentedControls.buttons["Unsorted"].firstMatch.tap()
        XCTAssertTrue(app.buttons["Unsorted image"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(app.buttons["Unsorted refreshed"].waitForExistence(timeout: 8))
    }

    @MainActor func testImageDetailCollectionSheetAndActionMenu() {
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let tile = app.buttons["Sample poster"]
        XCTAssertTrue(tile.waitForExistence(timeout: 20))
        tile.tap()
        XCTAssertFalse(app.buttons["Image history"].exists)
        let collections = app.buttons["In other collections"]
        for _ in 0..<2 where !collections.isHittable { app.swipeUp() }
        XCTAssertTrue(collections.waitForExistence(timeout: 8))
        collections.tap()
        let sheet = app.navigationBars["In other collections"]
        XCTAssertTrue(sheet.waitForExistence(timeout: 8))
        let typography = app.buttons["Typography"]
        XCTAssertTrue(typography.waitForExistence(timeout: 8))
        let add = app.buttons["Add Typography to favourites"]
        let remove = app.buttons["Remove Typography from favourites"]
        XCTAssertTrue(add.exists)
        XCTAssertFalse(app.buttons["Add Architecture to favourites"].exists)
        snapshot("Image detail collection sheet")
        add.tap()
        XCTAssertTrue(remove.waitForExistence(timeout: 8))
        app.buttons["Close"].tap()
        XCTAssertTrue(sheet.waitForNonExistence(timeout: 8))
        collections.tap()
        XCTAssertTrue(remove.waitForExistence(timeout: 8))
        remove.tap()
        XCTAssertTrue(add.waitForExistence(timeout: 8))
        if UIDevice.current.userInterfaceIdiom == .phone {
            let mediumY = sheet.frame.minY
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.35, dy: 0.76))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.35, dy: 0.31)))
            XCTAssertLessThan(sheet.frame.minY, mediumY - 80)
        }
        typography.tap()
        XCTAssertTrue(app.navigationBars["Typography"].waitForExistence(timeout: 8))
        app.navigationBars.buttons.element(boundBy: 0).tap()

        app.buttons["Image actions"].tap()
        XCTAssertTrue(app.buttons["Download"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Copy link"].exists)
        XCTAssertFalse(app.buttons["New collection…"].exists)
        snapshot("Image detail action menu")
        app.buttons["Report…"].tap()
        XCTAssertTrue(app.navigationBars["Report image"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.navigationBars["Report image"].buttons["Send"].exists)
    }

    @MainActor func testStartupUsesSystemAppearanceAndCenteredLoading() {
        continueAfterFailure = false
        let dark = XCUIDevice.shared.appearance == .dark
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-slow-start", "-appearance", dark ? "Light" : "Dark"]
        app.launch()

        let opening = app.staticTexts["Opening Currents"]
        XCTAssertTrue(opening.waitForExistence(timeout: 2))
        snapshot(dark ? "Dark startup" : "Light startup")
        XCTAssertEqual(opening.frame.midY, app.frame.midY, accuracy: 55)
        let brightness = backgroundBrightness(app.screenshot().image)
        if dark { XCTAssertLessThan(brightness, 0.25) }
        else { XCTAssertGreaterThan(brightness, 0.75) }

        let loading = app.staticTexts["Loading images"]
        XCTAssertTrue(loading.waitForExistence(timeout: 8))
        snapshot("Centered feed loading")
        XCTAssertEqual(loading.frame.midX, app.frame.midX, accuracy: 12)
        XCTAssertEqual(loading.frame.midY, app.frame.midY, accuracy: 65)
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        XCTAssertFalse(loading.exists)

        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        XCTAssertTrue(app.buttons["Moderation"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.staticTexts["Appearance"].exists)
        for section in ["Account", "Feed", "Subscription"] {
            XCTAssertTrue(app.buttons[section].exists)
        }
        app.buttons["Feed"].tap()
        let feed = app.navigationBars["Feed"]
        XCTAssertTrue(feed.waitForExistence(timeout: 8))
        XCTAssertTrue(app.staticTexts["Excluded collections"].waitForExistence(timeout: 8))
        feed.buttons["Save"].tap()
        XCTAssertTrue(app.staticTexts["Settings saved."].waitForExistence(timeout: 8))
        feed.buttons.element(boundBy: 0).tap()
        app.buttons["Subscription"].tap()
        XCTAssertTrue(app.staticTexts["Subscribed"].waitForExistence(timeout: 8))
    }

    @MainActor func testNativeRefreshIndicatorWithSlowFeed() {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-slow-refresh"]
        app.launch()
        let picker = app.segmentedControls["feedTabs"]
        XCTAssertTrue(picker.waitForExistence(timeout: 20))
        picker.buttons["Discover"].tap()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        let indicator = app.descendants(matching: .any)["pullToRefreshIndicator"].firstMatch
        XCTAssertTrue(indicator.waitForExistence(timeout: 2))
        XCTAssertLessThan(indicator.frame.midY, app.buttons["Sample poster"].frame.minY)
        snapshot("Native refresh indicator")
        XCTAssertTrue(app.buttons["General refreshed"].waitForExistence(timeout: 8))
        XCTAssertTrue(indicator.waitForNonExistence(timeout: 3))
    }

    @MainActor func testOrganizeImageDetailsAndRelated() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-organize-inspector"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()
        let cover = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(cover.waitForExistence(timeout: 8))
        cover.tap()
        let image = app.buttons["Architecture save"]
        XCTAssertTrue(image.waitForExistence(timeout: 8))
        image.tap()

        let segments = app.segmentedControls["organizeImageTabs"]
        XCTAssertTrue(segments.waitForExistence(timeout: 8))
        XCTAssertTrue(segments.buttons["Details"].isSelected)
        XCTAssertTrue(app.buttons["Find similar in library"].exists)
        XCTAssertTrue(app.staticTexts["Palette"].exists)
        snapshot("Organize image details")
        let source = app.buttons["Edit Source URL"]
        for _ in 0..<4 where !source.isHittable { app.swipeUp() }
        XCTAssertTrue(source.isHittable)
        source.tap()
        let link = app.textFields["https://example.com"]
        XCTAssertTrue(link.waitForExistence(timeout: 5))
        snapshot("Source URL editor")
        link.tap()
        link.press(forDuration: 1)
        app.menuItems["Select All"].tap()
        link.typeText("https://design.example/poster")
        app.navigationBars.buttons["Save"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["design.example"].firstMatch.waitForExistence(timeout: 5))
        snapshot("Updated source")
        source.tap()
        link.tap()
        link.press(forDuration: 1)
        app.menuItems["Select All"].tap()
        link.typeText(XCUIKeyboardKey.delete.rawValue)
        app.navigationBars.buttons["Save"].tap()
        XCTAssertTrue(app.buttons["Add Source URL"].waitForExistence(timeout: 5))
        for _ in 0..<4 where !app.buttons["Find similar in library"].isHittable { app.swipeDown() }
        segments.buttons["Related"].tap()
        let related = app.buttons["Related poster"]
        XCTAssertTrue(related.waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Architecture save"].isHittable)
        snapshot("Organize related images")
        related.tap()
        XCTAssertTrue(app.buttons["Image actions"].waitForExistence(timeout: 8))
        XCTAssertFalse(segments.isHittable)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(segments.buttons["Related"].isSelected)
        XCTAssertTrue(related.waitForExistence(timeout: 8))

        segments.buttons["Details"].tap()
        let altEdit = app.buttons["Edit Alt text"]
        for _ in 0..<4 where !altEdit.isHittable { app.swipeUp() }
        XCTAssertTrue(altEdit.isHittable)
        altEdit.tap()
        let editor = app.navigationBars["Alt text"]
        XCTAssertTrue(editor.waitForExistence(timeout: 8))
        let input = app.descendants(matching: .any)["organizeImageAltInput"].firstMatch
        input.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.3)).tap()
        input.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: "Architecture save".count) + "Updated poster description")
        XCTAssertEqual(input.value as? String, "Updated poster description")
        editor.buttons["Save"].tap()
        XCTAssertTrue(editor.waitForNonExistence(timeout: 8), app.debugDescription)
        XCTAssertTrue(app.staticTexts["Updated poster description"].exists)
    }

    @MainActor func testOrganizeImageActions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-organize-image-actions"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()
        let architecture = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(architecture.waitForExistence(timeout: 8))
        architecture.tap()
        let save = app.buttons["Architecture save"]
        XCTAssertTrue(save.waitForExistence(timeout: 8))
        func openActions() {
            if !save.isHittable { app.swipeDown() }
            save.press(forDuration: 0.65)
            XCTAssertTrue(app.navigationBars["Image actions"].waitForExistence(timeout: 8))
        }
        openActions()
        app.buttons["organizeImageSelect"].tap()
        let selection = app.staticTexts["organizeSelectionCount"]
        XCTAssertTrue(selection.waitForExistence(timeout: 8))
        XCTAssertEqual(selection.label, "1 selected")
        app.buttons["Cancel"].tap()

        openActions()
        app.buttons["Find similar in library"].tap()
        XCTAssertTrue(app.buttons["Similar poster"].waitForExistence(timeout: 8))
        app.navigationBars["Similar in library"].buttons.element(boundBy: 0).tap()

        openActions()
        app.buttons["Copy to collection"].tap()
        XCTAssertTrue(app.navigationBars["Copy to collection"].waitForExistence(timeout: 8))
        let typography = app.buttons["Typography"]
        XCTAssertTrue(typography.waitForExistence(timeout: 8))
        typography.tap()
        let copied = XCTNSPredicateExpectation(predicate: NSPredicate(format: "value CONTAINS %@", ", saved"), object: typography)
        XCTAssertEqual(XCTWaiter.wait(for: [copied], timeout: 8), .completed)
        typography.tap()
        let unsaved = XCTNSPredicateExpectation(predicate: NSPredicate(format: "NOT (value CONTAINS %@)", ", saved"),
                                                object: typography)
        XCTAssertEqual(XCTWaiter.wait(for: [unsaved], timeout: 8), .completed)
        app.navigationBars["Copy to collection"].buttons["Done"].tap()
        XCTAssertTrue(save.isHittable)

        openActions()
        let move = app.buttons["Move to collection"]
        XCTAssertTrue(move.waitForExistence(timeout: 8))
        move.tap()
        XCTAssertTrue(app.navigationBars["Move to collection"].waitForExistence(timeout: 8))
        typography.tap()
        let closed = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"),
                                               object: app.navigationBars["Move to collection"])
        XCTAssertEqual(XCTWaiter.wait(for: [closed], timeout: 8), .completed)
        XCTAssertFalse(save.exists)

        let second = app.buttons["Architecture save 2"]
        second.press(forDuration: 0.65)
        XCTAssertTrue(app.navigationBars["Image actions"].waitForExistence(timeout: 8))
        let remove = app.buttons["Remove from Architecture"]
        for _ in 0..<2 where !remove.isHittable { app.swipeUp() }
        XCTAssertTrue(app.buttons["Copy image"].exists)
        XCTAssertTrue(app.buttons["Copy link"].exists)
        XCTAssertTrue(app.buttons["Download"].exists)
        XCTAssertFalse(app.buttons["Remove from Typography"].exists)
        XCTAssertTrue(remove.isHittable)
        remove.tap()
        let removed = XCTNSPredicateExpectation(predicate: NSPredicate(format: "exists == false"), object: second)
        XCTAssertEqual(XCTWaiter.wait(for: [removed], timeout: 8), .completed)
    }

    @MainActor func testOrganizeSelectsSquareTilesAndRunsCollectionActions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-organize-bulk"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()
        let architecture = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(architecture.waitForExistence(timeout: 8))
        architecture.tap()
        let select = app.buttons["Select"]
        let first = app.buttons["Architecture save"]
        XCTAssertTrue(first.waitForExistence(timeout: 8))
        XCTAssertEqual(first.frame.width, first.frame.height, accuracy: 1)
        select.tap()
        first.tap()
        XCTAssertTrue(first.isSelected)
        let second = app.buttons["Architecture save 2"]
        let third = app.buttons["Architecture save 3"]
        second.press(forDuration: 0.05, thenDragTo: third)
        XCTAssertTrue(second.isSelected)
        XCTAssertTrue(third.isSelected)
        XCTAssertEqual(app.staticTexts["organizeSelectionCount"].label, "3 selected")
        snapshot("Organize square selection")

        let actions = app.buttons["Selection actions"]
        actions.tap()
        app.buttons["Copy to Collection"].tap()
        XCTAssertTrue(app.navigationBars["Copy to collection"].waitForExistence(timeout: 8))
        app.buttons["Typography"].tap()
        XCTAssertTrue(select.waitForExistence(timeout: 8))

        select.tap()
        first.tap()
        actions.tap()
        app.buttons["Move to Collection"].tap()
        XCTAssertTrue(app.navigationBars["Move to collection"].waitForExistence(timeout: 8))
        app.buttons["Typography"].tap()
        XCTAssertTrue(select.waitForExistence(timeout: 8))
        XCTAssertFalse(first.exists)

        let lastCopy = app.buttons["Architecture save 4"]
        select.tap()
        lastCopy.tap()
        app.buttons["Remove from collection"].tap()
        XCTAssertTrue(app.alerts["Remove from collection?"].waitForExistence(timeout: 8))
        app.buttons["Keep in Profile"].tap()
        XCTAssertTrue(select.waitForExistence(timeout: 8))
        XCTAssertFalse(lastCopy.exists)

        select.tap()
        second.tap()
        actions.tap()
        app.buttons["Attribution"].tap()
        let credit = app.textFields["Credit"]
        XCTAssertTrue(credit.waitForExistence(timeout: 8))
        credit.tap()
        credit.typeText("Test credit")
        app.navigationBars["Attribution"].buttons["Add"].tap()
        XCTAssertTrue(select.waitForExistence(timeout: 8))

        select.tap()
        second.tap()
        actions.tap()
        app.buttons["Add Labels"].tap()
        let label = app.switches["AI-generated"]
        XCTAssertTrue(label.waitForExistence(timeout: 8))
        label.coordinate(withNormalizedOffset: CGVector(dx: 1, dy: 0.5))
            .withOffset(CGVector(dx: -36, dy: 0)).tap()
        XCTAssertEqual(label.value as? String, "1")
        app.navigationBars["Labels"].buttons["Add"].tap()
        XCTAssertTrue(select.waitForExistence(timeout: 8))
    }

    @MainActor func testFormConfirmationsUseTheSheetToolbar() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()

        app.buttons["Add"].tap()
        app.buttons["Create collection"].tap()
        let creation = app.navigationBars["New collection"]
        XCTAssertTrue(creation.waitForExistence(timeout: 8))
        if UIDevice.current.userInterfaceIdiom == .phone {
            XCTAssertGreaterThan(creation.frame.minY, app.frame.height * 0.35)
        }
        let create = creation.buttons["Create"]
        XCTAssertTrue(create.exists)
        XCTAssertFalse(create.isEnabled)
        let name = app.textFields["Collection name"]
        name.tap()
        name.typeText("New library collection")
        XCTAssertTrue(create.isEnabled)
        create.tap()
        XCTAssertTrue(creation.waitForNonExistence(timeout: 8))

        app.buttons["Add"].tap()
        app.buttons["Upload images"].tap()
        let upload = app.navigationBars["Upload images"]
        XCTAssertTrue(upload.waitForExistence(timeout: 8))
        upload.buttons["Cancel"].tap()
        XCTAssertTrue(upload.waitForNonExistence(timeout: 8))

        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        app.buttons["Moderation"].tap()
        let preferences = app.navigationBars["Moderation"]
        XCTAssertTrue(preferences.waitForExistence(timeout: 8))
        preferences.buttons["Save"].tap()
        XCTAssertTrue(app.staticTexts["Preferences saved."].waitForExistence(timeout: 8))
    }

    @MainActor func testOrganizeCollectionToolbarActions() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-collection-toolbar"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()

        let covers = app.buttons.matching(identifier: "collectionCover")
        let architecture = covers.matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(architecture.waitForExistence(timeout: 8))
        architecture.tap()
        let bar = app.navigationBars["Architecture"]
        let more = bar.buttons["Collection options"]
        XCTAssertTrue(more.waitForExistence(timeout: 8))
        let counts = app.staticTexts["123 items · 9 sections"]
        XCTAssertTrue(counts.waitForExistence(timeout: 8))
        XCTAssertLessThan(bar.buttons["Select"].frame.maxX, more.frame.minX)
        snapshot("Collection toolbar")
        app.swipeUp()
        snapshot("Collection toolbar while scrolling")
        app.swipeDown()
        pullToRefresh(app)
        XCTAssertTrue(app.staticTexts["124 items · 9 sections"].waitForExistence(timeout: 8))

        more.tap()
        XCTAssertTrue(app.buttons["Share"].waitForExistence(timeout: 8))
        XCTAssertFalse(app.buttons["Move into"].isEnabled)
        app.buttons["Create section"].tap()
        let newSection = app.navigationBars["New section"]
        XCTAssertTrue(newSection.waitForExistence(timeout: 8))
        let name = app.textFields["Collection name"]
        name.tap()
        name.typeText("Lobby")
        snapshot("Collection primary action")
        newSection.buttons["Create"].tap()
        let lobby = covers.matching(NSPredicate(format: "label BEGINSWITH %@", "Lobby")).firstMatch
        XCTAssertTrue(lobby.waitForExistence(timeout: 8))

        lobby.tap()
        XCTAssertTrue(app.staticTexts["0 items"].waitForExistence(timeout: 8))
        app.navigationBars["Lobby"].buttons["Collection options"].tap()
        XCTAssertFalse(app.buttons["Create section"].exists)
        snapshot("Collection delete menu")
        app.buttons["Delete collection"].tap()
        let deletion = app.alerts["Delete Lobby?"]
        XCTAssertTrue(deletion.waitForExistence(timeout: 8))
        deletion.buttons["Delete"].tap()
        XCTAssertTrue(bar.waitForExistence(timeout: 8))
        XCTAssertFalse(lobby.exists)
        bar.buttons.element(boundBy: 0).tap()

        app.buttons["Sort collections"].tap()
        XCTAssertTrue(app.buttons["Alphabetical"].exists)
        app.buttons["Recent activity"].tap()
        let typography = covers.matching(NSPredicate(format: "label BEGINSWITH %@", "Typography")).firstMatch
        XCTAssertTrue(typography.waitForExistence(timeout: 8))
        typography.tap()
        let typographyBar = app.navigationBars["Typography"]
        let typographyMore = typographyBar.buttons["Collection options"]
        typographyMore.tap()
        app.buttons["Pin"].tap()
        typographyMore.tap()
        XCTAssertTrue(app.buttons["Unpin"].exists)
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.1, dy: 0.65)).tap()
        typographyBar.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(typography.waitForExistence(timeout: 8))
        XCTAssertTrue(covers.firstMatch.label.hasPrefix("Typography"))
        XCTAssertTrue(typography.label.contains("Pinned"))
        typography.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3)).press(forDuration: 1)
        XCTAssertTrue(app.buttons["Unpin"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Move into"].exists)
        XCTAssertFalse(app.buttons["Grid options"].exists)
        app.buttons["Edit"].tap()
        let edit = app.navigationBars["Edit collection"]
        XCTAssertTrue(edit.waitForExistence(timeout: 8))
        XCTAssertEqual(app.textFields["Name"].value as? String, "Typography")
        edit.buttons["Save"].tap()
        XCTAssertTrue(edit.waitForNonExistence(timeout: 8))
        typography.tap()
        typographyMore.tap()
        app.buttons["Move into"].tap()
        let move = app.navigationBars["Move into"]
        XCTAssertTrue(move.waitForExistence(timeout: 8))
        let target = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(target.waitForExistence(timeout: 8))
        target.tap()
        XCTAssertTrue(move.waitForNonExistence(timeout: 8))
        typographyBar.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(architecture.waitForExistence(timeout: 8))
        XCTAssertFalse(typography.exists)
        architecture.tap()
        XCTAssertTrue(typography.waitForExistence(timeout: 8))
    }

    @MainActor func testOrganizeGridViewOptionsAndSelectionEdge() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-organize-grids"]
        app.launch()
        let organize = tab("Organize", in: app)
        XCTAssertTrue(organize.waitForExistence(timeout: 20))
        organize.tap()
        let cover = app.buttons.matching(identifier: "collectionCover")
            .matching(NSPredicate(format: "label BEGINSWITH %@", "Architecture")).firstMatch
        XCTAssertTrue(cover.waitForExistence(timeout: 8))
        cover.tap()
        let photo = app.buttons["Architecture save"]
        XCTAssertTrue(photo.waitForExistence(timeout: 8))
        chooseGrid("Square Grid", in: app)
        let squareSize = photo.frame.height
        chooseGrid("Aspect Ratio Grid", in: app)
        XCTAssertTrue(photo.waitForExistence(timeout: 8))
        snapshot("Aspect ratio grid")
        chooseGrid("Masonry Grid", in: app)
        XCTAssertTrue(photo.waitForExistence(timeout: 8))
        XCTAssertGreaterThan(photo.frame.height, squareSize + 10)
        snapshot("Organize masonry grid")

        app.navigationBars["Architecture"].buttons.element(boundBy: 0).tap()
        cover.tap()
        XCTAssertTrue(photo.waitForExistence(timeout: 8))
        XCTAssertGreaterThan(photo.frame.height, squareSize + 10)
        app.buttons["Select"].tap()
        photo.tap()
        snapshot("Soft selection scroll edge")
        XCTAssertEqual(photo.frame.width, photo.frame.height, accuracy: 1)
        XCTAssertTrue(photo.isSelected)
        app.buttons["Cancel"].tap()
        XCTAssertGreaterThan(photo.frame.height, squareSize + 10)
        chooseGrid("Square Grid", in: app)
        XCTAssertEqual(photo.frame.width, photo.frame.height, accuracy: 1)
    }

    @MainActor func testActivityShowsFollowersAndFollowsBack() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments.append("--test-library")
        app.launch()
        let profile = tab("Profile", in: app)
        XCTAssertTrue(profile.waitForExistence(timeout: 20))
        profile.tap()
        app.buttons["Notifications"].tap()
        let follow = app.buttons["Follow back Casey"]
        let following = app.buttons["Following Casey"]
        XCTAssertTrue(follow.waitForExistence(timeout: 8))
        XCTAssertTrue(app.buttons["Following Ari"].exists)
        snapshot("Activity avatars and Follow back")
        follow.tap()
        XCTAssertTrue(following.waitForExistence(timeout: 8))
        app.navigationBars["Notifications"].buttons["Done"].tap()
        app.buttons["Notifications"].tap()
        XCTAssertTrue(following.waitForExistence(timeout: 8))
        following.tap()
        XCTAssertTrue(follow.waitForExistence(timeout: 8))
    }

    @MainActor private func chooseGrid(_ title: String, in app: XCUIApplication) {
        app.navigationBars["Architecture"].buttons["Collection options"].tap()
        app.buttons["Grid options"].tap()
        let option = app.buttons[title]
        XCTAssertTrue(option.waitForExistence(timeout: 8))
        option.tap()
    }

    @MainActor private func pullToRefresh(_ app: XCUIApplication) {
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.40))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85)))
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

    private func backgroundBrightness(_ image: UIImage) -> Double {
        guard let cg = image.cgImage, let sample = cg.cropping(to: CGRect(
            x: cg.width / 4, y: cg.height / 4, width: 1, height: 1
        )) else { return 1 }
        var pixel = [UInt8](repeating: 0, count: 4)
        guard let context = CGContext(data: &pixel, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 4,
                                      space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
        else { return 1 }
        context.draw(sample, in: CGRect(x: 0, y: 0, width: 1, height: 1))
        return Double(pixel.prefix(3).max() ?? 255) / 255
    }

    private func snapshot(_ name: String) {
        let image = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        image.name = name
        image.lifetime = .keepAlways
        add(image)
    }
}
