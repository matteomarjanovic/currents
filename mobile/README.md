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

Run the contract and layout tests with **swift test**. The **CurrentsUITests** scheme test opens the public live feed, follows related images, navigates back, and opens the search command. Select an iPhone simulator and use Product → Test. No publishing credentials are needed for these checks.

## Mobile behavior

Explore uses the web wordmark, Instrument Sans, theme colors, 16-point masonry gutters and image proportions. The top capsule returns home. The floating bar opens your profile, Explore, Organize, the add menu, and Search. Change feeds at the top of Explore. Notifications, settings, and additional links live at the top of your profile. Open a tile to swipe through its images, tap to zoom, or scroll into the related masonry. Long-press opens the quick actions drawer. Content visibility follows the AppView’s moderation preferences.

The clients use the production Currents origin for AppView requests. OAuth runs in the system authentication session. The app accepts the callback returned by that session and checks its scheme and endpoint before verifying the account. The iOS app and share extension use the same device-only Keychain group. Android stores credentials using Android Keystore-backed encrypted preferences and excludes preferences from device transfer. An upgrade imports the released app’s credential and clears its old storage. Signing out clears the local credential and requests server logout.

## Distribution

Keep the existing **is.currents.app** identifiers and store signing identities. Set the marketing version and build number in **Skip.env**. The iOS signing profiles for both the app and its share extension must include the shared Keychain access group. The app also needs its existing App Group entitlement to migrate the old share credential. Archive **Currents App** for an iOS device in Xcode.

For Android, supply the original upload key using the ignored **Android/app/keystore.properties** file consumed by the Gradle app target, then run **skip gradle -p Android bundleRelease**. Keep key material and signing passwords outside version control.
