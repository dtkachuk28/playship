#!/bin/sh
# Builds the app bundle for a throwaway app on Google Play, which
# internal/tools/sandboxcheck changes for real. The app is one empty screen:
# it exists because Google Play offers products only to an app that has
# released a build with the Play Billing Library, on any track.
#
#   scripts/sandbox-app.sh <package name> <output folder>
#
# Needs the Android SDK ($ANDROID_HOME), a JDK ($JAVA_HOME or PATH) and the
# Play Billing Library: the .aar file in $BILLING_AAR, or else the newest
# one that Gradle has downloaded for another project.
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
d8=$(find "$sdk/build-tools" -path '*/lib/d8.jar' 2>/dev/null | sort -V | tail -n 1)
[ -n "$aapt2" ] && [ -n "$d8" ] || fail "no aapt2 and d8 under $sdk/build-tools; set ANDROID_HOME"
# Final platforms only: android-36.1, not android-37.2-beta1.
platform=$(find "$sdk/platforms" -maxdepth 1 -name 'android-*' 2>/dev/null | grep -E 'android-[0-9.]+$' | sort -V | tail -n 1)
[ -n "$platform" ] || fail "no platform under $sdk/platforms"
target=${platform##*android-}
target=${target%%.*}

bin=${JAVA_HOME:+$JAVA_HOME/bin/}
"${bin}javac" -version >/dev/null 2>&1 || fail "no JDK found; set JAVA_HOME to a JDK"

# Google Play refuses a release with a version that is too old.
aar=${BILLING_AAR:-$(find "$HOME/.gradle/caches/modules-2/files-2.1/com.android.billingclient/billing" \
	-name 'billing-[0-9]*.aar' 2>/dev/null | sort -V | tail -n 1)}
[ -f "$aar" ] || fail "no Play Billing Library; download billing-<version>.aar from https://maven.google.com/web/index.html#com.android.billingclient:billing and set BILLING_AAR"

mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

unzip -q "$aar" -d "$work/billing"
# section NAME: the library's <NAME> elements, without the outer tag. Gradle
# would merge the two manifests; here the library's parts are copied in.
section() { sed -n "/<$1>/,/<\\/$1>/p" "$work/billing/AndroidManifest.xml" | sed '1d;$d'; }

cat >"$work/AndroidManifest.xml" <<XML
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="$package">
  <uses-permission android:name="com.android.vending.BILLING" />
  <queries>
$(section queries)
  </queries>
  <application android:label="playship sandbox">
    <activity android:name="sandbox.Main" android:exported="true">
      <intent-filter>
        <action android:name="android.intent.action.MAIN" />
        <category android:name="android.intent.category.LAUNCHER" />
      </intent-filter>
    </activity>
$(section application)
  </application>
</manifest>
XML

# Google Play takes each version code once, so count in minutes.
"$aapt2" compile --dir "$work/billing/res" -o "$work/res.zip"
"$aapt2" link --proto-format --auto-add-overlay -o "$work/linked.zip" -I "$platform/android.jar" \
	--manifest "$work/AndroidManifest.xml" --min-sdk-version 24 --target-sdk-version "$target" \
	--version-code "$(($(date +%s) / 60))" --version-name 1.0 "$work/res.zip"

# An app bundle is a zip: one folder per module, and BundleConfig.pb, which
# names the bundletool version whose rules it follows. The bytes are that
# one field of https://github.com/google/bundletool/blob/master/src/main/proto/config.proto
# There is so little to put in that bundletool itself is not needed.
mkdir -p "$work/bundle/base/manifest" "$work/bundle/base/dex" "$work/classes"
unzip -q "$work/linked.zip" -d "$work/linked"
mv "$work/linked/AndroidManifest.xml" "$work/bundle/base/manifest/"
mv "$work/linked/resources.pb" "$work/linked/res" "$work/bundle/base/"

# The empty screen and the library. A bundle without code would be refused:
# Google Play's automatic protection is on for a new app and needs some.
echo 'package sandbox; public class Main extends android.app.Activity {}' >"$work/Main.java"
"${bin}javac" --release 11 -nowarn -classpath "$platform/android.jar" -d "$work/classes" "$work/Main.java"
"${bin}java" -cp "$d8" com.android.tools.r8.D8 --map-diagnostics info none --release --min-api 24 --lib "$platform/android.jar" \
	--output "$work/bundle/base/dex" "$work/classes/sandbox/Main.class" "$work/billing/classes.jar"

printf '\012\010\022\0061.18.3' >"$work/bundle/BundleConfig.pb"
(cd "$work/bundle" && zip -qrD ../app.aab BundleConfig.pb base)

key=$out/upload.jks
[ -f "$key" ] || "${bin}keytool" -genkeypair -keystore "$key" -storepass sandbox -alias upload \
	-keyalg RSA -keysize 2048 -validity 10950 -dname "CN=playship sandbox" >/dev/null 2>&1
"${bin}jarsigner" -keystore "$key" -storepass sandbox "$work/app.aab" upload >/dev/null
mv "$work/app.aab" "$out/sandbox.aab"
echo "$out/sandbox.aab"
