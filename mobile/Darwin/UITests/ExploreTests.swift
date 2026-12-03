import XCTest

final class ExploreTests: XCTestCase {
    @MainActor func testBrowseLiveFeedAndInlineRelated() throws {
        let app = XCUIApplication()
        app.launch()
        let tile = app.buttons.matching(identifier: "saveTile").firstMatch
        guard tile.waitForExistence(timeout: 30) else { throw XCTSkip("The public Explore feed is unavailable.") }
        XCTAssertTrue(app.buttons["Search"].exists)
        XCTAssertTrue(app.segmentedControls["feedTabs"].exists)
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
        XCTAssertTrue(app.segmentedControls["feedTabs"].waitForExistence(timeout: 8))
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
        let creation = app.navigationBars["New collection"]
        XCTAssertTrue(creation.exists)
        if UIDevice.current.userInterfaceIdiom == .phone {
            XCTAssertGreaterThan(creation.frame.minY, app.frame.height * 0.35)
        }
        app.buttons["newCollectionParent"].tap()
        app.buttons["Architecture"].tap()
        app.textFields["Collection name"].tap()
        app.textFields["Collection name"].typeText("Study")
        creation.buttons["Create"].tap()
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
        let selector = app.segmentedControls["feedTabs"]
        XCTAssertEqual(selector.frame.midX, app.frame.midX, accuracy: 4)
        XCTAssertFalse(app.buttons["Go to home"].exists)
        for name in ["Personal", "General", "Collection"] { XCTAssertTrue(selector.buttons[name].exists) }
        selector.buttons["General"].tap()
        XCTAssertTrue(selector.buttons["General"].isSelected)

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
        if showSearch.isHittable { showSearch.tap() }
        field.tap()
        XCTAssertEqual(field.value as? String, "ocean")
        app.buttons["Search by color"].tap()
        XCTAssertTrue(app.textFields["Hex color"].exists || app.buttons["Log in to search by color"].exists)
    }

    @MainActor func testExploreSelectorStaysVisibleWhileScrolling() throws {
        let app = XCUIApplication()
        app.launch()
        let selector = app.segmentedControls["feedTabs"]
        XCTAssertTrue(selector.waitForExistence(timeout: 20))
        selector.buttons["General"].tap()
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
        feedTabs.buttons["General"].tap()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        XCTAssertTrue(app.buttons["General refreshed"].waitForExistence(timeout: 8))
        feedTabs.buttons["Personal"].tap()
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
        snapshot("Image detail action menu")
        app.buttons["Report…"].tap()
        XCTAssertTrue(app.navigationBars["Report image"].waitForExistence(timeout: 8))
        XCTAssertTrue(app.navigationBars["Report image"].buttons["Send"].exists)
    }

    @MainActor func testNativeRefreshIndicatorWithSlowFeed() {
        let app = XCUIApplication()
        app.launchArguments += ["--test-library", "--test-slow-refresh"]
        app.launch()
        let picker = app.segmentedControls["feedTabs"]
        XCTAssertTrue(picker.waitForExistence(timeout: 20))
        picker.buttons["General"].tap()
        XCTAssertTrue(app.buttons["Sample poster"].waitForExistence(timeout: 8))
        pullToRefresh(app)
        let indicator = app.descendants(matching: .any)["pullToRefreshIndicator"].firstMatch
        XCTAssertTrue(indicator.waitForExistence(timeout: 2))
        XCTAssertLessThan(indicator.frame.midY, app.buttons["Sample poster"].frame.minY)
        snapshot("Native refresh indicator")
        XCTAssertTrue(app.buttons["General refreshed"].waitForExistence(timeout: 8))
        XCTAssertTrue(indicator.waitForNonExistence(timeout: 3))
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
        let upload = app.navigationBars["Add an image"]
        XCTAssertTrue(upload.waitForExistence(timeout: 8))
        let saveImage = upload.buttons["Save"]
        XCTAssertFalse(saveImage.isEnabled)
        let url = app.textFields["Or paste an image URL"]
        url.tap()
        url.typeText("https://preview.example.invalid/0")
        saveImage.tap()
        XCTAssertTrue(upload.buttons["Done"].waitForExistence(timeout: 8))
        upload.buttons["Done"].tap()
        XCTAssertTrue(upload.waitForNonExistence(timeout: 8))

        tab("Profile", in: app).tap()
        app.buttons["Settings"].tap()
        app.buttons["Content preferences"].tap()
        let preferences = app.navigationBars["Content preferences"]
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
        let largeTitle = app.staticTexts["collectionLargeTitle"]
        for _ in 0..<2 where !largeTitle.isHittable { app.swipeDown() }
        XCTAssertTrue(largeTitle.isHittable)
        snapshot("Collection toolbar")
        app.swipeUp()
        snapshot("Collection toolbar counts while scrolling")
        let compactCounts = app.staticTexts["collectionCompactCounts"]
        XCTAssertTrue(compactCounts.isHittable)
        XCTAssertEqual(compactCounts.label, "123 items · 9 sections")
        XCTAssertLessThanOrEqual(compactCounts.frame.maxY, bar.frame.maxY)
        for _ in 0..<3 where !largeTitle.isHittable { app.swipeDown() }
        XCTAssertTrue(largeTitle.isHittable)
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
        app.buttons["View options"].tap()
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

    private func snapshot(_ name: String) {
        let image = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        image.name = name
        image.lifetime = .keepAlways
        add(image)
    }
}
