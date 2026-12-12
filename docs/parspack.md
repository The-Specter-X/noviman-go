# Direct comic delivery through Parspack

The [Parspack Secure Download guide](https://docs.parspack.com/download-host/activate-secure-download/) documents a shared secret, expiring links and client IP binding. Go implements the documented Nginx link calculation. PHP, an upload credential in Noviman and a second VPS are unnecessary.

## Configure the host once

1. Point a dedicated download domain such as `dl.medisonjan.ir` at the download host and enable valid HTTPS. The example domain is a placeholder. The reader must be able to reach it over HTTPS.
2. Create `public_html/comics/`. Request Secure Download for **this directory and its descendants** via a Parspack support ticket. Ask for the documented IP-bound formula, a strong random secret, disabled directory listings, and rejection of requests without valid signatures through every domain alias. Use a harmless test file first. Confirm the unprotected URL fails before uploading paid content.
3. Set both variables on the Go service and on the machine running the registration command. Store secrets in a restricted environment file. Do not commit them, log signed query strings or put the secret in the Android build.

```sh
NOVIMAN_COMIC_ORIGIN=https://dl.medisonjan.ir
NOVIMAN_COMIC_SECRET=<value-from-parspack>
```

4. Configure `NOVIMAN_TRUSTED_PROXIES` for your actual reverse proxies. The source IP Go signs must match the one Parspack sees. Check mobile data, Wi-Fi, dual-stack DNS and any CDN in front of the API. A CDN forwarding its own IP or using a different IP family can make links fail. Avoid shared caching on the download hostname and on manifests or redirects. Set private, no-store responses for protected media where the provider allows it.
5. Check signed test links work, expire, and fail from a different IP. Confirm origin aliases cannot bypass the check. The signed link is usable for up to 120 seconds on the same public IP, including a shared NAT. This is access control. A reader who receives the pixels can still save them.

## Publish a chapter

Create a series with the comic format. Assign a translator group. In the web workspace, save a chapter as a draft with an empty body and note its translation ID. It cannot be published or scheduled before the panels are registered.

Prepare numbered static WebP panels on your workstation. Use a separate input directory per chapter. The CLI accepts static, single-chunk lossy VP8 and lossless VP8L without metadata. Each panel may be up to 1080 × 1600 pixels and 8 MiB. A chapter may contain up to 2000 panels. Split tall images locally. The tool rejects invalid, animated, extended and oversized images and never converts comic files.

```sh
./noviman prepare-comic ./chapter-001 ./upload-001
```

This offline command requires only the binary. Choose a new output directory. It sorts files naturally, validates them, and copies each panel byte for byte to `upload-001/comics/<random-folder>/0001.webp` and so on. It writes the small `upload-001/manifest.json` alongside the comics directory. Neither source filenames nor arbitrary URLs are accepted from the manifest.

1. Copy the generated folder under `upload-001/comics/` to `public_html/comics/` on the protected host. Preserve the generated folder and file names. Use an encrypted upload method if available. Keep the manifest off the download host.
2. Verify the upload by comparing the file count and sizes and checking a harmless access test. Only move the manifest to the VPS.
3. With the Go service configuration, register the manifest for the correct translation. Replace the example ID with the ID from the website.

```sh
./noviman register-comic 123 ./manifest.json
```

Registration trusts the operator's manifest. It does not retrieve the images or check an incomplete upload. Register each folder once. Refresh the editor, confirm the panel count, and publish or schedule. For a replacement, use a fresh generated folder. An already published translation switches to the registered revision at commit.

## Delivery and removal

The app receives signed panel links after the Go API checks the exact translation entitlement. It fetches image bytes from Parspack using an isolated client with no Noviman bearer token or redirects. A 403 or 410 triggers one fresh authorization for that revision. The browser requests an authorized redirect as each image comes into view. Neither path forwards image bytes through the VPS for a remote chapter.

Suspension stops new authorizations. Existing URLs can remain usable until expiry. For an immediate takedown, also block the content at the download host. On permanent removal the database records affected remote filenames in `remote_removals`. The operator must remove these files at Parspack and reconcile the queue after confirming removal. The server has no FTP password. Check any external backups separately.
