#!/bin/sh
# Builds the app bundle for a throwaway app on Google Play, which
# internal/tools/sandboxcheck changes for real. The app has no code: it
# exists because Google Play offers products only to an app that has
# uploaded a build with the billing permission.
#
#   scripts/sandbox-app.sh <package name> <output folder>
#
# Needs the Android SDK ($ANDROID_HOME) and a JDK ($JAVA_HOME or PATH).
#
# The upload key is made on the first run and kept in the output folder.
# Its password is in this script, so use the key for nothing else.
set -eu

fail() {
	echo "sandbox-app: $1" >&2
	exit 1
}

[ $# -eq 2 ] || fail "usage: scripts/sandbox-app.sh <package name> <output folder>"
package=$1
out=$2
case ${package##*.} in
*sandbox*) ;;
*) fail "the last part of the package name has to contain \"sandbox\"" ;;
esac
case $package in
*[!A-Za-z0-9_.]*) fail "$package is not a package name" ;;
esac

sdk=${ANDROID_HOME:-$HOME/Library/Android/sdk}
aapt2=$(find "$sdk/build-tools" -name aapt2 2>/dev/null | sort -V | tail -n 1)
[ -n "$aapt2" ] || fail "no aapt2 under $sdk/build-tools; set ANDROID_HOME"
# Final platforms only: android-36.1, not android-37.2-beta1.
platform=$(find "$sdk/platforms" -maxdepth 1 -name 'android-*' 2>/dev/null | grep -E 'android-[0-9.]+$' | sort -V | tail -n 1)
[ -n "$platform" ] || fail "no platform under $sdk/platforms"
target=${platform##*android-}
target=${target%%.*}

bin=${JAVA_HOME:+$JAVA_HOME/bin/}
"${bin}java" -version >/dev/null 2>&1 || fail "no Java found; set JAVA_HOME to a JDK"

mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

cat >"$work/AndroidManifest.xml" <<XML
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="$package">
  <uses-permission android:name="com.android.vending.BILLING" />
  <application android:label="playship sandbox" android:hasCode="false">
    <activity android:name="android.app.Activity" android:exported="true">
      <intent-filter>
        <action android:name="android.intent.action.MAIN" />
        <category android:name="android.intent.category.LAUNCHER" />
      </intent-filter>
    </activity>
  </application>
</manifest>
XML

# Google Play takes each version code once, so count in minutes.
"$aapt2" link --proto-format -o "$work/linked.zip" -I "$platform/android.jar" \
	--manifest "$work/AndroidManifest.xml" --min-sdk-version 24 --target-sdk-version "$target" \
	--version-code "$(($(date +%s) / 60))" --version-name 1.0

# An app bundle is a zip: one folder per module, and BundleConfig.pb, which
# names the bundletool version whose rules it follows. The bytes are that
# one field of https://github.com/google/bundletool/blob/master/src/main/proto/config.proto
# With no code or resources there is nothing else to put in, so bundletool
# itself is not needed.
mkdir -p "$work/bundle/base/manifest"
unzip -q "$work/linked.zip" -d "$work/linked"
mv "$work/linked/AndroidManifest.xml" "$work/bundle/base/manifest/"
mv "$work/linked/resources.pb" "$work/bundle/base/"
printf '\012\010\022\0061.18.3' >"$work/bundle/BundleConfig.pb"
(cd "$work/bundle" && zip -qrD ../app.aab BundleConfig.pb base)

key=$out/upload.jks
[ -f "$key" ] || "${bin}keytool" -genkeypair -keystore "$key" -storepass sandbox -alias upload \
	-keyalg RSA -keysize 2048 -validity 10950 -dname "CN=playship sandbox" >/dev/null 2>&1
"${bin}jarsigner" -keystore "$key" -storepass sandbox "$work/app.aab" upload >/dev/null
mv "$work/app.aab" "$out/sandbox.aab"
echo "$out/sandbox.aab"
