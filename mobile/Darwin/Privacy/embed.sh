#!/bin/sh
set -eu

# SwiftPM places resources in separate bundles. Required API reasons belong
# at the root of each dynamic framework that references UserDefaults.
for framework in "$TARGET_BUILD_DIR/$FRAMEWORKS_FOLDER_PATH"/*.framework; do
    case "${framework##*/}" in
        Currents.framework) name=Currents ;;
        SkipUI.framework|SkipUI_*_PackageProduct.framework) name=SkipUI ;;
        *) continue ;;
    esac
    source_file="$SRCROOT/Privacy/$name/PrivacyInfo.xcprivacy"
    destination="$framework/PrivacyInfo.xcprivacy"
    # Respect a manifest provided by a future SkipUI release.
    if [ "$name" = SkipUI ] && [ -f "$destination" ]; then continue; fi
    if cmp -s "$source_file" "$destination"; then continue; fi
    cp "$source_file" "$destination"
    # Xcode has already signed the embedded copy. Leave SwiftPM's original alone.
    if [ "${CODE_SIGNING_ALLOWED:-YES}" = YES ] && [ -n "${EXPANDED_CODE_SIGN_IDENTITY:-}" ]; then
        /usr/bin/codesign --force --sign "$EXPANDED_CODE_SIGN_IDENTITY" --timestamp=none --preserve-metadata=identifier,entitlements,flags "$framework"
    fi
done
