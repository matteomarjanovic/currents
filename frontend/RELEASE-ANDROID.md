# Android release build

The current native target and build commands are in the [mobile guide](../mobile/README.md). The instructions below apply to the previously released Capacitor shell.


The day-to-day build (`gradlew installDebug`) is a **debug** build: debuggable, WebView-inspectable,
unsigned for distribution. Shipping to the Play Store needs a **signed release** build of an **AAB**.
This doc is the checklist.

## 0. Prerequisites on the backend (one-time)

The released app talks to whatever `PUBLIC_APPVIEW_URL` was baked in at build time. Point it at
`https://currents.is`; the production Caddy routes appview paths to the appview service. The AT
Protocol service identity remains `api.currents.is`. Make sure the production appview runs the
mobile code from this branch:

- CORS allows `capacitor://localhost` and `https://localhost`, and the `Authorization` header.
- `MOBILE_REDIRECT_SCHEMES` includes `is.currents.app://` (Android) and `currents://`
  (iOS and older Android builds); both are included by default.
- `GET /oauth/login` is registered (native in-app-browser flow).

(The production Compose Caddy routes these endpoints on `currents.is`.)

## 1. Production web build

```bash
cd frontend
# .env.production points native requests at the production root host:
#   PUBLIC_APPVIEW_URL=https://currents.is
#   CAPAWESOME_TOKEN=...   (needed to install @capawesome-team/* — see §6)
set -a; . ./.env; set +a
npm ci
npm run build:mobile    # CAPACITOR=1 vite build -> build-mobile/, then cap sync
```

**Always `build:mobile`, never `npm run build` + `cap sync`.** The two bundles differ: the web
build externalizes `@capawesome-team/capacitor-secure-preferences` into a bare import the webview
can't resolve (so `getAuthToken()` rejects and every native request fails), and it emits a service
worker that has no business inside the webview. They write to different directories for exactly
this reason, so a plain `npm run build` leaves `build-mobile/` untouched and `cap sync` refuses to
run rather than packaging the wrong thing.

## 2. Create a release signing keystore (one-time, keep it SAFE)

```bash
keytool -genkey -v -keystore currents-release.keystore \
  -alias currents -keyalg RSA -keysize 2048 -validity 10000
```

- Store the `.keystore` file and its passwords in a password manager / secrets vault.
- **If you lose this keystore you can never update the app on the Play Store.** Back it up.
- Do **not** commit it (see §5 gitignore).

## 3. Signing config (already wired — you only create keystore.properties)

The Gradle signing config and `.gitignore` entries are **already in this repo**
(`app/build.gradle` and `android/.gitignore`). You only need to create the secrets file.

Create `frontend/android/keystore.properties` (gitignored). `storeFile` is resolved relative to
`frontend/android/` (where the keystore typically lives) — so just use its filename, or an absolute path:

```properties
storeFile=currents-release.keystore
storePassword=********
keyAlias=currents
keyPassword=********
```

For reference, this is the config already present in `app/build.gradle` (above `android {`):

```gradle
def keystoreProps = new Properties()
def keystorePropsFile = rootProject.file("keystore.properties")
if (keystorePropsFile.exists()) {
    keystoreProps.load(new FileInputStream(keystorePropsFile))
}
```

and inside `android { ... }` (note `rootProject.file` so the relative `storeFile` resolves against
`android/`, and the signingConfig is only applied when `keystore.properties` exists):

```gradle
    signingConfigs {
        release {
            if (keystorePropsFile.exists()) {
                storeFile rootProject.file(keystoreProps['storeFile'])
                storePassword keystoreProps['storePassword']
                keyAlias keystoreProps['keyAlias']
                keyPassword keystoreProps['keyPassword']
            }
        }
    }
    buildTypes {
        release {
            if (keystorePropsFile.exists()) {
                signingConfig signingConfigs.release
            }
            minifyEnabled false
            proguardFiles getDefaultProguardFile('proguard-android.txt'), 'proguard-rules.pro'
        }
    }
```

> R8 minification is **off** (safest with Capacitor plugins, which use reflection). To shrink the
> AAB later, set `minifyEnabled true` + `shrinkResources true` and switch to
> `proguard-android-optimize.txt` — then runtime-test the release build before shipping.

## 4. Version + build the AAB

Bump per release in `app/build.gradle` (`versionCode` must increase every upload; currently `2`):

```gradle
versionCode 3
versionName "1.0.1"
```

Then:

```bash
cd frontend/android
JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home" ./gradlew bundleRelease
# output: app/build/outputs/bundle/release/app-release.aab   (upload this to Play)
# (or ./gradlew assembleRelease for a signed APK for sideloading)
```

Sanity-check the signed APK installs and the release build still logs in / uploads / shares.

## 5. .gitignore (already partly there)

Add to `frontend/android/.gitignore` (or root) — **never commit secrets**:

```
keystore.properties
*.keystore
*.jks
```

## 6. Licensing / plugins

- `@capawesome-team/capacitor-secure-preferences` is a **paid Capawesome Insiders** plugin. Confirm
  the Insiders license covers **production distribution** (not just dev). `CAPAWESOME_TOKEN` is only
  needed at install/build time, not at runtime.
- All other plugins (`send-intent`, `@capacitor/*`, `@capacitor-community/safe-area`,
  `@capawesome/capacitor-accessibility-preferences`) are MIT/free.

## 7. Play Console

0. **Create a Google Play developer account** (one-time, if you don't have one): go to
   <https://play.google.com/console>, sign in with a Google account, pay the **one-time $25** fee,
   and complete **identity verification** (legal name / address / phone, possibly a government ID;
   takes hours–days). Note Google's policy for **new personal accounts**: you must run a **closed
   test with ≥20 opted-in testers for 14 continuous days** before you can apply for production
   access. An **organization** account skips the 20-tester rule but needs a D-U-N-S number.
1. Create the app in Play Console (package `is.currents.app`).
2. **Data safety** form: declare camera usage and that shared images/links are processed; declare
   auth/account data. Provide a **privacy policy URL** (the app already has `/privacy`).
3. **Content rating** questionnaire (note: it's a UGC image app with moderation — describe the
   moderation/labeling system).
4. Upload the AAB to **Internal testing** first → test on real installs → promote to Closed/Open/Production.
5. `targetSdkVersion` is 36 (current) — meets Play's recent-target requirement.

## Checklist before each release

- [ ] `PUBLIC_APPVIEW_URL` = production, prod backend has mobile CORS + both callback schemes + `GET /oauth/login`
- [ ] `npm run build:mobile` (**not** `npm run build` — see §1)
- [ ] `versionCode` bumped
- [ ] `bundleRelease` produces a **signed** AAB
- [ ] Smoke test the signed build: login, browse, upload (gallery + camera), save/unsave, share image + link
- [ ] Upload to Internal testing
