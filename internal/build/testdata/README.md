# Test files

Made with Google's own tools, so that the tests compare this package with what Android builds really contain. None of them holds a private key, and the certificates were made for these tests only.

| File | Made with |
| --- | --- |
| `manifest.axml`, `manifest.pb` | `aapt2 link` without and with `--proto-format`, from the same `AndroidManifest.xml` |
| `release.pb` | The same as `manifest.pb`, without `android:debuggable` |
| `pages-4k.so`, `pages-16k.so` | The NDK's `clang -shared` with `-Wl,-z,max-page-size=4096` and `16384` |
| `v2.apk`, `v3.apk` | `apksigner sign` with only that signature scheme enabled, using the certificate in `rsa.p7` |
| `rsa.p7`, `ec.p7`, `debug.p7`, `short.p7` | The signature block `jarsigner` adds under `META-INF/`. `debug.p7` uses the subject of the Android debug key, and `short.p7` a certificate that ends in 2029. |

The expected fingerprints in the tests are from `keytool -exportcert` and `shasum -a 256`.
