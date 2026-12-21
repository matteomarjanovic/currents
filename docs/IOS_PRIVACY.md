# Currents iOS privacy review

This worksheet covers the native iPhone and iPad app and Save to Currents share
extension including StoreKit subscriptions. Use it to review the signed release in
App Store Connect. Updating a manifest does not publish App Privacy answers.

## App Store Connect

Open Apps → Currents → App Privacy. Use the public
[privacy policy](https://currents.is/privacy). The public
[support page](https://currents.is/support) provides general, billing and privacy contacts.
Verify the deployed production pages before submission.

Select **Yes, we collect data from this app**. The proposed declarations below
treat the data as linked to the account and do not declare tracking. All rows
use **App Functionality**. Add **Product Personalization** only where checked.

| App Privacy field | Product Personalization | Evidence |
| --- | --- | --- |
| Contact Info → Name | | Display name on the public profile |
| Contacts | | Follows form a social graph. The app does not read the device address book. |
| User Content → Photos or Videos | Yes | Saved images, avatars, banners and shared images. Image embeddings support personalized discovery. |
| User Content → Other User Content | Yes | Collections, notes, descriptions, source links, profile fields and reports |
| User Content → Customer Support | | Support requests and moderation disputes linked to the account |
| Search History | | Up to 20 recent submitted searches per account and the color trial ledger |
| Identifiers → User ID | Yes | AT Protocol DID and handle, account-specific feeds and settings |
| Purchases → Purchase History | | Supporter subscription and entitlement records |
| Usage Data → Product Interaction | Yes | Saves, pins, hidden images, selections and seen notifications |
| Diagnostics → Other Diagnostic Data | | Operational request and error logs. Treat as linkable unless the deployment demonstrates otherwise. |

Review this against the service that actually ships. In particular:

- Check whether any additional diagnostics, location derivation, persistent device
  identifiers or analytics are used by infrastructure for native requests. The
  native targets contain no Umami integration. Websites opened separately in
  Safari have their own analytics.
- The support link opens the user's email app. Currents does not read the
  device's email address. Recheck Email Address if contact details start being
  collected in the app. A source URL intentionally shared for a save is user
  content. The extension sends the selected URL for image discovery and does
  not read browser history.
- StoreKit handles payment details. Currents links a random UUID to the account
  and records transaction identifiers, product, dates, environment and revocation
  status. Include purchase history and account identifiers. Deleting the account
  removes this mapping and does not stop Apple billing. Verify disclosures against
  [the StoreKit implementation](STOREKIT.md) before publishing.
- Never mark an identifier as unlinked solely because it is a DID or a hash.
  Revisit tracking if a partner starts combining app data with other companies'
  data for advertising, ad measurement or sale to a data broker.

## Release checks

1. Archive the Currents App scheme for iOS. In Xcode Organizer generate the
   privacy report for that archive. Compare it to the table and review the
   extension and all embedded SDKs after each dependency update.
2. Check for `PrivacyInfo.xcprivacy` in the app and ShareExtension.appex.
   The Currents framework uses app-only UserDefaults for three preferences
   (CA92.1). SkipUI includes an AppStorage wrapper (C56D.1). The Xcode build
   phase in `mobile/Darwin/Privacy/embed.sh` supplies the declarations to embedded
   framework copies and refreshes their signatures. Check any future upstream
   manifest before changing that fallback.
3. Check signed-in Settings → Help and legal and the signed-out privacy and
   terms links. Verify search history removal and permanent deletion on a
   disposable account. Deactivation should preserve preferences.
4. Validate the archive in Xcode before uploading. Resolve any privacy warnings
   before submission. Publish the App Privacy answers separately in App Store Connect.

[Apple data definitions](https://developer.apple.com/app-store/app-privacy-details/) ·
[Required reason APIs](https://developer.apple.com/documentation/bundleresources/describing-use-of-required-reason-api) ·
[Privacy manifests](https://developer.apple.com/documentation/bundleresources/adding-a-privacy-manifest-to-your-app-or-third-party-sdk)
