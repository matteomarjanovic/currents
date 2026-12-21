# Currents Supporter on iOS

The existing Polar checkout remains the web purchase path. In App Store Connect
use one auto-renewable group with the same access level for both products.
These identifiers reserve the Pro naming for a future tier. Both currently
unlock the same Supporter features. There is no lower priced tier yet.

| Product ID | Period | Reference US price |
| --- | --- | --- |
| `is.currents.app.pro.monthly` | 1 month | $6.99 |
| `is.currents.app.pro.yearly` | 1 year | $69.99 |

Use StoreKit's localized display price in the app. Family Sharing is off.
The main bundle is `is.currents.app`. No Apple private key goes into the app.

## Purchase and restoration

The app requests an opaque UUID from `POST /api/apple/account` just before
purchase. Both Apple and Polar checkout entry points check for existing access.
The app passes the UUID as appAccountToken and sends the verified transaction's
JWS to `POST /api/apple/transactions`. It finishes the transaction after the
backend acknowledges it. Restore is initiated by the user with AppStore.sync.
The listener handles updates, and unfinished purchases retry on the next launch.
A purchase with another account's UUID cannot be transferred by restoring it.

The backend verifies ES256, the certificate chain against the fingerprint of
[Apple Root CA G3](https://www.apple.com/certificateauthority/), the App Store
signing extensions, bundle ID, product, ownership and environment. It verifies
the signed transaction nested within V2 notifications and signed renewal info
for a billing grace period. Trust checks are offline at signing time. No client
flag, price, local Xcode receipt or anonymous webhook grants access. The stored
original transaction ID is bound to the first token. Older transactions cannot
overwrite later renewals. Subscription cancellation leaves access until expiry.
Refunds and revocations end access when their updates arrive.

The supporter_access view combines active grants. Always filter Apple rows by
the server's environment. Polar-only cancellation must never operate on an Apple
plan. Deactivation preserves the mapping. Permanent deletion removes it and the
transaction rows, so late notifications cannot recreate a deleted account.
A returning customer with a deleted token may need support before buying again.

## Test environments

- The Currents StoreKit scheme uses a local catalog in Darwin/UITests. Use
  Product → Test for the hosted test. No real charge or Apple Account is required.
  The normal Currents App scheme uses the App Store catalog outside tests.
  Run CurrentsUITests/ExploreTests/testSupporterOptions on iOS 26.2 to exercise
  the purchase button. The simulator fixture checks for a local Xcode transaction
  with the expected product and account UUID. On this Mac the 26.3 runtime
  returns SKInternalErrorDomain code 3 when configuring SKTestSession.
  Never ship the StoreKit test catalog in the release app.
- For real Apple Sandbox tests run the Currents Sandbox scheme from Xcode on a physical iPhone
  with a dedicated Currents account. This scheme passes `--staging` at launch.
  Launch from Xcode each time. The simulator signs local test transactions,
  which the staging server deliberately rejects. The Mac mini sets
  `APPLE_IAP_ENVIRONMENT=Sandbox`. Enter the **Sandbox** URL only under App Store
  Connect → General → App Information → App Store Server Notifications, Version 2:
  `https://dev.currents.is/api/apple/notifications`. Production is disabled by
  default. The separate production URL is `https://currents.is/api/apple/notifications`.
- Check a verified purchase, renewal, cancellation, restore after reinstall,
  refund and deletion. Confirm access in the same web account, no second
  checkout, and no effect on a different signed-in account. Local fixture tests
  cannot establish that Apple's server delivery and the live mapping work.
- Before enabling production, configure the numeric `APPLE_APP_ID` and
  `APPLE_IAP_ENVIRONMENT=Production`. Verify App Review and TestFlight routing
  for sandbox purchases without granting live access. Plan recovery for missed
  notifications via App Store Server API reconciliation. The current flow
  depends on signed notifications and device submissions. No API key is used
  for offline verification. Check the [privacy worksheet](IOS_PRIVACY.md) and
  [Polar setup](POLAR.md) before release.
