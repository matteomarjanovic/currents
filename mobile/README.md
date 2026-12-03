# Currents mobile

Open **Project.xcworkspace** in Xcode and select **Currents App**. The shared SwiftUI source is in **Sources/Currents**. Skip Lite translates it to Kotlin and Jetpack Compose for Android. The Android staggered grid and system share intents use platform APIs directly.

## Run locally

Install Xcode, Homebrew and Skip on macOS. Android builds also require a JDK and an Android SDK with the platform selected by the pinned Skip packages (API 37) and Build Tools 36.0.0. Point ANDROID_HOME at your SDK and review Google's SDK licenses in Android Studio. See the [Skip installation guide](https://skip.dev/docs/gettingstarted/).

From this directory, run either target on a simulator or emulator.

    skip app launch --ios
    skip app launch --android

To compile without launching a device:

    xcodebuild -workspace Project.xcworkspace -scheme 'Currents App' \
      -destination 'generic/platform=iOS Simulator' SKIP_ACTION=none build
    skip gradle -p Android assembleDebug

Run the contract and layout tests with **swift test**. The **CurrentsUITests** suite covers live feed navigation and tab switching. Its save-sheet and library tests use an isolated simulator account for writes and indexing delays. Select an iPhone simulator and use Product → Test. No publishing credentials are needed for these checks.

## Mobile behavior

Explore shows Personal, General, and Collection as segmented tabs above the masonry grid. The Collection feed recommends images based on one of your collections, sections, or favourites. Explore remembers the last collection selected on this device for each account. The segmented controls in Explore and Organize stay visible while scrolling. Explore, Organize, Profile, and Search use system tabs with separate navigation histories. Collection cards show a four-image cover, name, save count, and section count when applicable. Organize opens on Collections, with a horizontal Unsorted rail before the collection covers. All shows the full library. Pull down to refresh in Explore, Organize, and Profile. Tap Unsorted to open its full grid, or open a collection to browse its sections and saves. The Add menu contains Create collection and Upload images. Notifications, settings, and additional links live at the top of your profile. Open an image to swipe through its neighbors, zoom, or scroll into related images. Long-press a tile to open its save sheet. Profile (Unsorted) appears first, followed by the image’s suggested destination. Open a collection to choose the whole collection or a section. The first save closes the sheet. Reopening it lets you add more destinations until you tap Done. Content visibility follows the AppView’s moderation preferences.

The clients use the production Currents origin for AppView requests. OAuth runs in the system authentication session. The app accepts the callback returned by that session and checks its scheme and endpoint before verifying the account. The iOS app and share extension use the same device-only Keychain group. Android stores credentials using Android Keystore-backed encrypted preferences and excludes preferences from device transfer. An upgrade imports the released app’s credential and clears its old storage. Signing out clears the local credential and requests server logout.

## Distribution

Keep the existing **is.currents.app** identifiers and store signing identities. Set the marketing version and build number in **Skip.env**. The iOS signing profiles for both the app and its share extension must include the shared Keychain access group. The app also needs its existing App Group entitlement to migrate the old share credential. Archive **Currents App** for an iOS device in Xcode.

For Android, supply the original upload key using the ignored **Android/app/keystore.properties** file consumed by the Gradle app target, then run **skip gradle -p Android bundleRelease**. Keep key material and signing passwords outside version control.
